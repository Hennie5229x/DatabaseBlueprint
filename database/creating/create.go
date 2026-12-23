package creating

import (
	"blueprint/cli/spinner"
	"blueprint/connections"
	"blueprint/database"
	sqlservermodels "blueprint/database/discovery/SQLServer/models"
	"blueprint/database/scripting"
	"blueprint/models"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
)

func Create(input models.CommandInput) error {
	argument := ""
	if len(input.Arguments) > 0 {
		argument = input.Arguments[0]
	}

	id, conn := connections.GetConnection(argument)
	if id == "" || conn == nil {
		return fmt.Errorf("connection not found")
	}

	directory := conn.Name
	applyConnectionOverrides(conn, input.StringFlags)

	connectionDetails := fmt.Sprintf("Server: %s\nPort: %s\nDatabase: %s\nUser: %s\n", conn.Server, conn.Port, conn.Database, conn.User)
	if !scripting.AskYesNo(fmt.Sprintf("%s\nDo you want to create %s?", connectionDetails, conn.Database), false) {
		return nil
	}

	resolved, err := connections.ResolvePassword(*conn)
	if err != nil {
		return err
	}
	conn = &resolved

	switch conn.Type {
	case models.SqlServer:
		return createSQLServer(*conn, directory)
	case models.PostgreSql:
		return createPostgreSQL(*conn, directory)
	default:
		return fmt.Errorf("create is not supported for %s", conn.Type)
	}
}

func createPostgreSQL(conn models.Connection, directory string) error {
	runOrder, phased, err := loadPostgreSQLRunOrder(directory)
	if err != nil {
		return err
	}
	metadata, err := loadPostgreSQLDatabaseMetadata(directory)
	if err != nil {
		return err
	}
	adminDB, err := database.PostgreSQLConnectToDatabase(conn, "postgres")
	if err != nil {
		return err
	}
	exists, err := database.PostgreSQLDatabaseExists(adminDB, conn.Database)
	if err != nil {
		return err
	}
	if exists {
		if !scripting.AskYesNo(fmt.Sprintf("Database %s already exists. Overwrite it?", conn.Database), false) {
			return nil
		}
		if err := database.PostgreSQLDropDatabase(adminDB, conn.Database); err != nil {
			return err
		}
	}
	startTime := time.Now()
	if err := database.PostgreSQLCreateDatabase(adminDB, conn.Database, metadata); err != nil {
		return err
	}
	targetDB, err := database.PostgreSQLConnectToDatabase(conn, conn.Database)
	if err != nil {
		return err
	}
	if phased {
		if err := executePostgreSQLPhase(targetDB, directory, runOrder, "pre_data"); err != nil {
			return err
		}
	} else {
		if _, err := executeRunOrder(targetDB, directory); err != nil {
			return err
		}
		if err := executePostgreSQLSequenceOwnership(targetDB, directory); err != nil {
			return err
		}
	}
	if _, err := executePostgreSQLTableData(targetDB, directory); err != nil {
		return err
	}
	if phased {
		if err := executePostgreSQLPhase(targetDB, directory, runOrder, "post_data"); err != nil {
			return err
		}
	}
	if err := executePostgreSQLSequenceStates(targetDB, directory); err != nil {
		return err
	}
	if !phased {
		if _, err := executeForeignKeys(targetDB, directory); err != nil {
			return err
		}
		if err := executePostgreSQLIndexes(targetDB, directory); err != nil {
			return err
		}
	}
	printCreateSummary("PostgreSQL", conn.Database, startTime)
	return nil
}

func loadPostgreSQLDatabaseMetadata(directory string) (database.PostgreSQLDatabaseMetadata, error) {
	path := filepath.Join(directory, "Database.json")
	contents, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return database.PostgreSQLDatabaseMetadata{}, nil
		}
		return database.PostgreSQLDatabaseMetadata{}, err
	}
	var metadata database.PostgreSQLDatabaseMetadata
	if err := json.Unmarshal(contents, &metadata); err != nil {
		return database.PostgreSQLDatabaseMetadata{}, err
	}
	return metadata, nil
}

func createSQLServer(conn models.Connection, directory string) error {
	masterDB, err := database.SQLServerConnectToDatabase(conn, "master")
	if err != nil {
		return err
	}

	exists, err := database.SQLServerDatabaseExists(masterDB, conn.Database)
	if err != nil {
		return err
	}

	if exists {
		if !scripting.AskYesNo(fmt.Sprintf("Database %s already exists. Overwrite it?", conn.Database), false) {
			return nil
		}

		if err := database.SQLServerDropDatabase(masterDB, conn.Database); err != nil {
			return err
		}
	}

	startTime := time.Now()
	metadata, err := loadDatabaseMetadata(directory)
	if err != nil {
		return err
	}

	if err := database.SQLServerCreateDatabase(masterDB, conn.Database, metadata.Collation); err != nil {
		return err
	}

	targetDB, err := database.SQLServerConnectToDatabase(conn, conn.Database)
	if err != nil {
		return err
	}

	if _, err := executeRunOrder(targetDB, directory); err != nil {
		return err
	}

	if _, err := executeTableData(targetDB, directory); err != nil {
		return err
	}

	if _, err := executeForeignKeys(targetDB, directory); err != nil {
		return err
	}

	printCreateSummary("SQL Server", conn.Database, startTime)

	return nil
}

func printCreateSummary(engine, databaseName string, startTime time.Time) {
	fmt.Print(formatCreateSummary(engine, databaseName, time.Since(startTime)))
}

func formatCreateSummary(engine, databaseName string, elapsed time.Duration) string {
	return fmt.Sprintf("%s database %s created and exported schema objects and table data restored.\n\nTotal time: %.2fs\n",
		engine, databaseName, elapsed.Seconds())
}

func loadDatabaseMetadata(directory string) (sqlservermodels.DatabaseMetadata, error) {
	path := filepath.Join(directory, "Database.json")
	contents, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return sqlservermodels.DatabaseMetadata{}, nil
		}
		return sqlservermodels.DatabaseMetadata{}, err
	}

	var metadata sqlservermodels.DatabaseMetadata
	if err := json.Unmarshal(contents, &metadata); err != nil {
		return sqlservermodels.DatabaseMetadata{}, err
	}

	return metadata, nil
}

func executeRunOrder(db *gorm.DB, directory string) (int, error) {
	runOrderPath := filepath.Join(directory, "RunOrder.json")
	contents, err := os.ReadFile(runOrderPath)
	if err != nil {
		return 0, err
	}

	var runOrder sqlservermodels.RunOrderFile
	if err := json.Unmarshal(contents, &runOrder); err != nil {
		return 0, err
	}

	schemaItems := make(sqlservermodels.RunOrderFile, 0, len(runOrder))
	for _, item := range runOrder {
		file := filepath.ToSlash(item.File)
		if !strings.HasPrefix(file, "ForeignKeys/") && !strings.HasPrefix(file, "Indexes/") && !strings.HasPrefix(file, "SequenceOwnership/") {
			schemaItems = append(schemaItems, item)
		}
	}

	schemaSpinner := spinner.New("Schema", "Creating schema")
	pauseForSpinner()
	err = db.Transaction(func(tx *gorm.DB) error {
		for index, item := range schemaItems {
			schemaSpinner.Update(fmt.Sprintf("[%d/%d] %s", index+1, len(schemaItems), item.Name))

			filePath := filepath.Join(directory, item.File)
			contents, err := os.ReadFile(filePath)
			if err != nil {
				return err
			}

			if err := tx.Exec(string(contents)).Error; err != nil {
				return fmt.Errorf("execute %s: %w", item.File, err)
			}
		}
		return nil
	})
	if err != nil {
		schemaSpinner.Stop("Failed")
		return 0, err
	}
	schemaSpinner.Stop(fmt.Sprintf("%d objects created", len(schemaItems)))

	return len(schemaItems), nil
}

func executePostgreSQLIndexes(db *gorm.DB, directory string) error {
	indexFiles, err := sqlFilesRecursive(filepath.Join(directory, "Indexes"))
	if err != nil {
		return err
	}
	if len(indexFiles) == 0 {
		return nil
	}
	indexSpinner := spinner.New("Indexes", "Applying indexes")
	for index, indexFile := range indexFiles {
		relativePath, _ := filepath.Rel(directory, indexFile)
		indexSpinner.Update(fmt.Sprintf("[%d/%d] %s", index+1, len(indexFiles), filepath.ToSlash(relativePath)))
		contents, err := os.ReadFile(indexFile)
		if err != nil {
			indexSpinner.Stop("Failed")
			return err
		}
		if err := db.Exec(string(contents)).Error; err != nil {
			indexSpinner.Stop("Failed")
			return fmt.Errorf("execute %s: %w", filepath.ToSlash(relativePath), err)
		}
	}
	indexSpinner.Stop(fmt.Sprintf("%d indexes applied", len(indexFiles)))
	return nil
}

func executePostgreSQLSequenceOwnership(db *gorm.DB, directory string) error {
	tableFiles, err := sqlFilesRecursive(filepath.Join(directory, "Tables"))
	if err != nil || len(tableFiles) == 0 {
		return err
	}
	contents, err := os.ReadFile(filepath.Join(directory, "RunOrder.json"))
	if err != nil {
		return err
	}
	var runOrder sqlservermodels.RunOrderFile
	if err := json.Unmarshal(contents, &runOrder); err != nil {
		return err
	}
	ownership := make(sqlservermodels.RunOrderFile, 0)
	for _, item := range runOrder {
		if strings.HasPrefix(filepath.ToSlash(item.File), "SequenceOwnership/") {
			ownership = append(ownership, item)
		}
	}
	if len(ownership) == 0 {
		return nil
	}
	ownershipSpinner := spinner.New("Ownership", "Applying sequence ownership")
	for index, item := range ownership {
		ownershipSpinner.Update(fmt.Sprintf("[%d/%d] %s", index+1, len(ownership), item.Name))
		fileContents, err := os.ReadFile(filepath.Join(directory, item.File))
		if err != nil {
			ownershipSpinner.Stop("Failed")
			return err
		}
		if err := db.Exec(string(fileContents)).Error; err != nil {
			ownershipSpinner.Stop("Failed")
			return fmt.Errorf("execute %s: %w", item.File, err)
		}
	}
	ownershipSpinner.Stop(fmt.Sprintf("%d sequence ownership links applied", len(ownership)))
	return nil
}

func executePostgreSQLTableData(db *gorm.DB, directory string) (int, error) {
	type tableRef struct {
		SchemaPath string `json:"schema_path"`
		NamePath   string `json:"name_path"`
	}
	var manifest struct {
		Tables           []tableRef `json:"tables"`
		DeferConstraints bool       `json:"defer_constraints"`
	}
	manifestPath := filepath.Join(directory, "DataOrder.json")
	contents, err := os.ReadFile(manifestPath)
	if err != nil {
		if os.IsNotExist(err) {
			dataSpinner := spinner.New("Data", "Inserting table data")
			dataSpinner.Stop("0 rows inserted")
			return 0, nil
		}
		return 0, err
	}
	if err := json.Unmarshal(contents, &manifest); err != nil {
		return 0, err
	}
	dataSpinner := spinner.New("Data", "Inserting table data")
	count := 0
	dataPath := filepath.Join(directory, "TableData")
	err = db.Transaction(func(tx *gorm.DB) error {
		if manifest.DeferConstraints {
			if err := tx.Exec("SET CONSTRAINTS ALL DEFERRED").Error; err != nil {
				return err
			}
		}
		for index, table := range manifest.Tables {
			dataSpinner.Update(fmt.Sprintf("[%d/%d] %s", index+1, len(manifest.Tables), filepath.ToSlash(filepath.Join(table.SchemaPath, table.NamePath))))
			dir := filepath.Join(dataPath, table.SchemaPath, table.NamePath)
			files, err := sqlFilesRecursive(dir)
			if err != nil {
				return err
			}
			for _, file := range files {
				sql, err := os.ReadFile(file)
				if err != nil {
					return err
				}
				if err := tx.Exec(string(sql)).Error; err != nil {
					relative, _ := filepath.Rel(directory, file)
					return fmt.Errorf("execute %s: %w", filepath.ToSlash(relative), err)
				}
				count++
			}
		}
		return nil
	})
	if err != nil {
		dataSpinner.Stop("Failed")
		return 0, err
	}
	dataSpinner.Stop(fmt.Sprintf("%d rows inserted", count))
	return count, nil
}

func executePostgreSQLSequenceStates(db *gorm.DB, directory string) error {
	path := filepath.Join(directory, "SequenceStates.json")
	contents, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var states []struct {
		SchemaName string `json:"schema_name"`
		Name       string `json:"name"`
		LastValue  string `json:"last_value"`
		IsCalled   bool   `json:"is_called"`
	}
	if err := json.Unmarshal(contents, &states); err != nil {
		return err
	}
	if len(states) == 0 {
		return nil
	}
	sequenceSpinner := spinner.New("Sequences", "Restoring sequence states")
	for index, state := range states {
		sequenceSpinner.Update(fmt.Sprintf("[%d/%d] %s.%s", index+1, len(states), state.SchemaName, state.Name))
		lastValue, err := strconv.ParseInt(state.LastValue, 10, 64)
		if err != nil {
			sequenceSpinner.Stop("Failed")
			return fmt.Errorf("invalid saved sequence value for %s.%s: %w", state.SchemaName, state.Name, err)
		}
		qualified := database.QuotePostgreSQLIdentifier(state.SchemaName) + "." + database.QuotePostgreSQLIdentifier(state.Name)
		regclass := database.QuotePostgreSQLLiteral(qualified) + "::regclass"
		query := "SELECT pg_catalog.setval(" + regclass + ", " + strconv.FormatInt(lastValue, 10) + ", " + fmt.Sprintf("%t", state.IsCalled) + ")"
		if err := db.Exec(query).Error; err != nil {
			sequenceSpinner.Stop("Failed")
			return fmt.Errorf("restore sequence state for %s.%s: %w", state.SchemaName, state.Name, err)
		}
	}
	sequenceSpinner.Stop(fmt.Sprintf("%d sequence states restored", len(states)))
	return nil
}

func executeForeignKeys(db *gorm.DB, directory string) (int, error) {
	contents, err := os.ReadFile(filepath.Join(directory, "RunOrder.json"))
	if err != nil {
		return 0, err
	}

	var runOrder sqlservermodels.RunOrderFile
	if err := json.Unmarshal(contents, &runOrder); err != nil {
		return 0, err
	}

	foreignKeys := make(sqlservermodels.RunOrderFile, 0)
	for _, item := range runOrder {
		if strings.HasPrefix(filepath.ToSlash(item.File), "ForeignKeys/") {
			foreignKeys = append(foreignKeys, item)
		}
	}

	foreignKeySpinner := spinner.New("Foreign Keys", "Applying foreign keys")
	pauseForSpinner()
	for index, item := range foreignKeys {
		foreignKeySpinner.Update(fmt.Sprintf("[%d/%d] %s", index+1, len(foreignKeys), item.Name))
		pauseForSpinner()

		fileContents, err := os.ReadFile(filepath.Join(directory, item.File))
		if err != nil {
			foreignKeySpinner.Stop("Failed")
			return 0, err
		}
		if err := db.Exec(string(fileContents)).Error; err != nil {
			foreignKeySpinner.Stop("Failed")
			return 0, fmt.Errorf("execute %s: %w", item.File, err)
		}
	}
	foreignKeySpinner.Stop(fmt.Sprintf("%d foreign keys applied", len(foreignKeys)))

	return len(foreignKeys), nil
}

func executeTableData(db *gorm.DB, directory string) (int, error) {
	tableDataPath := filepath.Join(directory, "TableData")
	dataFiles, err := sqlFilesRecursive(tableDataPath)
	if err != nil {
		return 0, err
	}

	dataSpinner := spinner.New("Data", "Inserting table data")
	pauseForSpinner()
	if len(dataFiles) == 0 {
		dataSpinner.Stop("0 rows inserted")
		return 0, nil
	}

	tableBatches := make(map[string]*tableDataBatch)
	tableNames := make([]string, 0)
	for _, filePath := range dataFiles {
		relativePath, err := filepath.Rel(tableDataPath, filePath)
		if err != nil {
			dataSpinner.Stop("Failed")
			return 0, err
		}

		tableName := filepath.Dir(relativePath)
		batch := tableBatches[tableName]
		if batch == nil {
			batch = &tableDataBatch{Name: filepath.ToSlash(tableName)}
			tableBatches[tableName] = batch
			tableNames = append(tableNames, tableName)
		}

		contents, err := os.ReadFile(filePath)
		if err != nil {
			dataSpinner.Stop("Failed")
			return 0, err
		}
		batch.SQL.Write(contents)
		batch.SQL.WriteString("\n")
		batch.Rows++
	}
	sort.Strings(tableNames)

	rowCount := len(dataFiles)
	err = db.Transaction(func(tx *gorm.DB) error {
		for index, tableName := range tableNames {
			batch := tableBatches[tableName]
			dataSpinner.Update(fmt.Sprintf("[%d/%d] %s", index+1, len(tableNames), batch.Name))
			pauseForSpinner()

			if err := tx.Exec(batch.SQL.String()).Error; err != nil {
				return fmt.Errorf("execute TableData/%s: %w", batch.Name, err)
			}
		}
		return nil
	})
	if err != nil {
		dataSpinner.Stop("Failed")
		return 0, err
	}

	dataSpinner.Stop(fmt.Sprintf("%d rows inserted", rowCount))

	return rowCount, nil
}

type tableDataBatch struct {
	Name string
	SQL  strings.Builder
	Rows int
}

func sqlFilesRecursive(directory string) ([]string, error) {
	if _, err := os.Stat(directory); err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	files := make([]string, 0)
	if err := filepath.WalkDir(directory, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".sql" {
			return nil
		}

		files = append(files, path)
		return nil
	}); err != nil {
		return nil, err
	}

	sort.Strings(files)
	return files, nil
}

func pauseForSpinner() {
	time.Sleep(50 * time.Millisecond)
}

func applyConnectionOverrides(conn *models.Connection, overrides map[string]string) {
	if overrides["server"] != "" {
		conn.Server = overrides["server"]
	}
	if overrides["port"] != "" {
		conn.Port = overrides["port"]
	}
	if overrides["database"] != "" {
		conn.Database = overrides["database"]
	}
	if overrides["user"] != "" {
		conn.User = overrides["user"]
	}
	if overrides["password"] != "" {
		conn.Password = overrides["password"]
	}
}
