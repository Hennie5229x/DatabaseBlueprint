package postgresql

import (
	"blueprint/cli/spinner"
	"blueprint/database"
	"blueprint/database/discovery/PostgreSQL/models"
	"blueprint/database/discovery/PostgreSQL/queries"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"gorm.io/gorm"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func Export(db *gorm.DB, directory string) error {
	return ExportWithOptions(db, directory, false, false)
}

func ExportWithOptions(db *gorm.DB, directory string, dataOnly, schemaOnly bool) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SET LOCAL search_path TO pg_catalog").Error; err != nil {
			return err
		}
		if !dataOnly {
			if err := exportDatabase(tx, directory); err != nil {
				return err
			}
		}
		if !schemaOnly {
			return exportTableData(tx, directory, !dataOnly)
		}
		return nil
	})
}

func exportTableData(db *gorm.DB, directory string, foreignKeysAfterData bool) error {
	sequences, err := queries.Sequences(db)
	if err != nil {
		return fmt.Errorf("discover PostgreSQL sequences for data export: %w", err)
	}
	sequenceStates := make([]models.SequenceState, 0, len(sequences))
	if err := writeWithProgress("Sequence Data", "sequence states", sequences, func(sequence models.Sequence) string { return sequence.SchemaName + "." + sequence.Name }, func(sequence models.Sequence) error {
		state, err := readPostgreSQLSequenceState(db, sequence)
		if err != nil {
			return err
		}
		sequenceStates = append(sequenceStates, state)
		return nil
	}); err != nil {
		return err
	}
	if err := writeJSON(filepath.Join(directory, "SequenceStates.json"), sequenceStates); err != nil {
		return err
	}
	tables, err := queries.Tables(db)
	if err != nil {
		return fmt.Errorf("discover PostgreSQL tables for data export: %w", err)
	}
	dependencies, err := queries.DataDependencies(db)
	if err != nil {
		return fmt.Errorf("discover PostgreSQL foreign-key data dependencies: %w", err)
	}
	order, deferConstraints, err := orderDataTables(tables, dependencies, foreignKeysAfterData)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(directory, "TableData"), 0o755); err != nil {
		return err
	}
	if err := writeWithProgress("Table Data", "table data", order, func(table models.Table) string { return table.SchemaName + "." + table.Name }, func(table models.Table) error {
		const batchSize = 500
		usedNames := make(map[string]bool)
		for offset := 0; ; offset += batchSize {
			rows, err := queries.TableDataStatements(db, table.SchemaName, table.Name, offset, batchSize)
			if err != nil {
				return fmt.Errorf("read rows from %s.%s: %w", table.SchemaName, table.Name, err)
			}
			if len(rows) == 0 {
				break
			}
			for index, row := range rows {
				name, err := tableDataFileName(row.KeyValues, offset+index+1, usedNames)
				if err != nil {
					return fmt.Errorf("name row in %s.%s: %w", table.SchemaName, table.Name, err)
				}
				file := filepath.Join(directory, "TableData", fileComponent(table.SchemaName), fileComponent(table.Name), name+".sql")
				if err := writeSQL(file, row.Statement); err != nil {
					return err
				}
			}
			if len(rows) < batchSize {
				break
			}
		}
		return nil
	}); err != nil {
		return err
	}
	return writeJSON(filepath.Join(directory, "DataOrder.json"), struct {
		Tables           []dataTableRef `json:"tables"`
		DeferConstraints bool           `json:"defer_constraints"`
	}{dataTableRefs(order), deferConstraints})
}

func readPostgreSQLSequenceState(db *gorm.DB, sequence models.Sequence) (models.SequenceState, error) {
	qualified := database.QuotePostgreSQLIdentifier(sequence.SchemaName) + "." + database.QuotePostgreSQLIdentifier(sequence.Name)
	var values struct {
		LastValue string
		IsCalled  bool
	}
	result := db.Raw("SELECT last_value::text AS last_value, is_called FROM " + qualified).Scan(&values)
	if result.Error != nil {
		return models.SequenceState{}, fmt.Errorf("read sequence state for %s.%s: %w", sequence.SchemaName, sequence.Name, result.Error)
	}
	if result.RowsAffected != 1 {
		return models.SequenceState{}, fmt.Errorf("read sequence state for %s.%s: expected one row, got %d", sequence.SchemaName, sequence.Name, result.RowsAffected)
	}
	// GORM's Scan resets its destination, so retain the discovered identity separately.
	return models.SequenceState{
		SchemaName: sequence.SchemaName,
		Name:       sequence.Name,
		LastValue:  values.LastValue,
		IsCalled:   values.IsCalled,
	}, nil
}

func tableDataFileName(keyValues string, rowNumber int, used map[string]bool) (string, error) {
	name := fmt.Sprintf("%d", rowNumber)
	if keyValues != "" {
		var values []string
		if err := json.Unmarshal([]byte(keyValues), &values); err != nil {
			return "", err
		}
		parts := make([]string, 0, len(values))
		for _, value := range values {
			part := fileComponent(value)
			if part == "" {
				part = "_"
			}
			parts = append(parts, part)
		}
		if len(parts) > 0 {
			name = strings.Join(parts, "-")
		}
	}
	// Composite keys can produce the same joined name, and text keys can exceed filesystem limits.
	if used[name] || len(name) > 180 {
		hash := sha256.Sum256([]byte(keyValues))
		if len(name) > 160 {
			name = name[:160]
		}
		name += "-" + hex.EncodeToString(hash[:8])
	}
	used[name] = true
	return name, nil
}

type dataTableRef struct {
	Schema     string `json:"schema"`
	Name       string `json:"name"`
	SchemaPath string `json:"schema_path"`
	NamePath   string `json:"name_path"`
}

func dataTableRefs(tables []models.Table) []dataTableRef {
	refs := make([]dataTableRef, 0, len(tables))
	for _, table := range tables {
		refs = append(refs, dataTableRef{Schema: table.SchemaName, Name: table.Name, SchemaPath: fileComponent(table.SchemaName), NamePath: fileComponent(table.Name)})
	}
	return refs
}

func orderDataTables(tables []models.Table, dependencies []queries.DataDependency, foreignKeysAfterData bool) ([]models.Table, bool, error) {
	byName := make(map[string]models.Table, len(tables))
	for _, table := range tables {
		byName[table.SchemaName+"."+table.Name] = table
	}
	deps := make(map[string]map[string]bool, len(tables))
	for _, table := range tables {
		deps[table.SchemaName+"."+table.Name] = map[string]bool{}
	}
	for _, dep := range dependencies {
		child, parent := dep.TableSchema+"."+dep.TableName, dep.ReferencedSchema+"."+dep.ReferencedName
		if _, ok := byName[child]; !ok {
			continue
		}
		if _, ok := byName[parent]; !ok {
			continue
		}
		previous, seen := deps[child][parent]
		if seen {
			deps[child][parent] = previous && dep.Deferrable
		} else {
			deps[child][parent] = dep.Deferrable
		}
	}
	remaining := make(map[string]bool, len(byName))
	for name := range byName {
		remaining[name] = true
	}
	ordered := make([]models.Table, 0, len(tables))
	deferConstraints := false
	for len(remaining) > 0 {
		ready := make([]string, 0)
		for name := range remaining {
			blocked := false
			for parent := range deps[name] {
				if remaining[parent] {
					blocked = true
					break
				}
			}
			if !blocked {
				ready = append(ready, name)
			}
		}
		if len(ready) == 0 {
			// A full restore adds foreign keys after loading the data. Cyclic
			// references therefore need no deferred constraints in that case.
			if foreignKeysAfterData {
				for name := range remaining {
					ready = append(ready, name)
				}
				sort.Strings(ready)
				for _, name := range ready {
					ordered = append(ordered, byName[name])
				}
				return ordered, false, nil
			}
			for child := range remaining {
				for parent, deferrable := range deps[child] {
					if remaining[parent] && !deferrable {
						return nil, false, fmt.Errorf("table data has a non-deferrable foreign-key cycle involving %s and %s", child, parent)
					}
				}
			}
			deferConstraints = true
			for name := range remaining {
				ready = append(ready, name)
			}
		}
		sort.Strings(ready)
		for _, name := range ready {
			if !remaining[name] {
				continue
			}
			ordered = append(ordered, byName[name])
			delete(remaining, name)
		}
	}
	return ordered, deferConstraints, nil
}

func exportDatabase(db *gorm.DB, directory string) error {
	metadata, err := database.PostgreSQLReadDatabaseMetadata(db)
	if err != nil {
		return fmt.Errorf("read PostgreSQL database metadata: %w", err)
	}
	if err := writeJSON(filepath.Join(directory, "Database.json"), metadata); err != nil {
		return err
	}

	schemas, err := queries.Schemas(db)
	if err != nil {
		return fmt.Errorf("discover PostgreSQL schemas: %w", err)
	}
	sequences, err := queries.Sequences(db)
	if err != nil {
		return fmt.Errorf("discover PostgreSQL sequences: %w", err)
	}
	types, err := queries.Types(db)
	if err != nil {
		return fmt.Errorf("discover PostgreSQL types: %w", err)
	}
	for index := range types {
		switch types[index].Kind {
		case "e":
			types[index].EnumLabels, err = queries.EnumLabels(db, types[index].OID)
		case "c":
			types[index].Attributes, err = queries.CompositeAttributes(db, types[index].OID)
		}
		if err != nil {
			return fmt.Errorf("discover details for PostgreSQL type %s.%s: %w", types[index].SchemaName, types[index].Name, err)
		}
	}
	columnGenerations, err := queries.ColumnGenerations(db)
	if err != nil {
		return fmt.Errorf("discover PostgreSQL identity columns and sequence defaults: %w", err)
	}
	if err := writeJSON(filepath.Join(directory, "ColumnGeneration.json"), columnGenerations); err != nil {
		return err
	}
	tables, err := queries.Tables(db)
	if err != nil {
		return fmt.Errorf("discover PostgreSQL tables: %w", err)
	}
	partitions, err := queries.Partitions(db)
	if err != nil {
		return fmt.Errorf("discover PostgreSQL partitions: %w", err)
	}
	foreignTables, err := queries.ForeignTables(db)
	if err != nil {
		return fmt.Errorf("discover PostgreSQL foreign tables: %w", err)
	}
	columns, err := queries.TableColumns(db)
	if err != nil {
		return fmt.Errorf("discover PostgreSQL table columns: %w", err)
	}
	constraints, err := queries.TableConstraints(db)
	if err != nil {
		return fmt.Errorf("discover PostgreSQL table constraints: %w", err)
	}
	indexes, err := queries.Indexes(db)
	if err != nil {
		return fmt.Errorf("discover PostgreSQL indexes: %w", err)
	}
	routines, err := queries.Routines(db)
	if err != nil {
		return fmt.Errorf("discover PostgreSQL functions and procedures: %w", err)
	}
	views, err := queries.Views(db)
	if err != nil {
		return fmt.Errorf("discover PostgreSQL views: %w", err)
	}
	triggers, err := queries.Triggers(db)
	if err != nil {
		return fmt.Errorf("discover PostgreSQL triggers: %w", err)
	}
	columnsByTable := make(map[uint32][]models.Column)
	for _, table := range tables {
		if table.OID == 0 {
			return fmt.Errorf("missing PostgreSQL OID for table %s.%s", table.SchemaName, table.Name)
		}
	}
	for _, column := range columns {
		if column.TableOID == 0 {
			return fmt.Errorf("missing PostgreSQL table OID for column %s.%s.%s", column.SchemaName, column.TableName, column.Name)
		}
		columnsByTable[column.TableOID] = append(columnsByTable[column.TableOID], column)
	}
	constraintsByTable := make(map[uint32][]models.TableConstraint)
	for _, constraint := range constraints {
		if constraint.TableOID == 0 {
			return fmt.Errorf("missing PostgreSQL table OID for constraint %s.%s.%s", constraint.SchemaName, constraint.TableName, constraint.Name)
		}
		constraintsByTable[constraint.TableOID] = append(constraintsByTable[constraint.TableOID], constraint)
	}

	order := make(models.RunOrder, 0, len(schemas)+len(types)+len(sequences)*2+len(routines)+len(tables)+len(constraints)+len(views)+len(triggers)+len(indexes)*2)
	if err := writeWithProgress("Schemas", "schemas", schemas, func(schema models.Schema) string { return schema.Name }, func(schema models.Schema) error {
		file := filepath.ToSlash(filepath.Join("Schemas", fileComponent(schema.Name)+".sql"))
		if err := writeSQL(filepath.Join(directory, filepath.FromSlash(file)), CreateSchemaSQL(schema)); err != nil {
			return err
		}
		order = append(order, schemaStep(file, schema.Name, "pg_namespace", schema.OID, "pre_data"))
		return nil
	}); err != nil {
		return err
	}
	if err := writeWithProgress("Data Types", "types", types, func(typ models.Type) string { return typ.SchemaName + "." + typ.Name }, func(typ models.Type) error {
		file := filepath.ToSlash(filepath.Join("Types", fileComponent(typ.SchemaName), fileComponent(typ.Name)+".sql"))
		if err := writeSQL(filepath.Join(directory, filepath.FromSlash(file)), CreateTypeSQL(typ)); err != nil {
			return err
		}
		order = append(order, schemaStep(file, typ.SchemaName+"."+typ.Name, "pg_type", typ.OID, "pre_data"))
		return nil
	}); err != nil {
		return err
	}
	creatableSequences := make([]models.Sequence, 0, len(sequences))
	for _, sequence := range sequences {
		if !sequence.IsIdentity {
			creatableSequences = append(creatableSequences, sequence)
		}
	}
	if err := writeWithProgress("Sequences", "sequences", creatableSequences, func(sequence models.Sequence) string { return sequence.SchemaName + "." + sequence.Name }, func(sequence models.Sequence) error {
		if sequence.IsIdentity {
			// Identity sequences are created with their table's identity column.
			return nil
		}
		file := filepath.ToSlash(filepath.Join("Sequences", fileComponent(sequence.SchemaName), fileComponent(sequence.Name)+".sql"))
		if err := writeSQL(filepath.Join(directory, filepath.FromSlash(file)), CreateSequenceSQL(sequence)); err != nil {
			return err
		}
		order = append(order, schemaStep(file, SequenceRunOrder(sequence), "pg_class", sequence.OID, "pre_data"))
		if ownership := SequenceOwnershipSQL(sequence); ownership != "" {
			ownerFile := filepath.ToSlash(filepath.Join("SequenceOwnership", fileComponent(sequence.SchemaName), fileComponent(sequence.Name)+".sql"))
			if err := writeSQL(filepath.Join(directory, filepath.FromSlash(ownerFile)), ownership); err != nil {
				return err
			}
			order = append(order, dependentStep(ownerFile, SequenceRunOrder(sequence)+" ownership", "pre_data", address("pg_class", sequence.OID), address("pg_class", sequence.OwnerTableOID)))
		}
		return nil
	}); err != nil {
		return err
	}
	if err := writeRoutinesWithProgress(directory, &order, routines); err != nil {
		return err
	}
	if err := writeWithProgress("Tables", "tables", tables, func(table models.Table) string { return table.SchemaName + "." + table.Name }, func(table models.Table) error {
		return writePostgreSQLTable(directory, &order, table, columnsByTable, constraintsByTable)
	}); err != nil {
		return err
	}
	foreignKeys := make([]models.TableConstraint, 0)
	for _, tableConstraints := range constraintsByTable {
		for _, constraint := range tableConstraints {
			if constraint.Kind == "f" {
				foreignKeys = append(foreignKeys, constraint)
			}
		}
	}
	sort.Slice(foreignKeys, func(i, j int) bool {
		if foreignKeys[i].SchemaName != foreignKeys[j].SchemaName {
			return foreignKeys[i].SchemaName < foreignKeys[j].SchemaName
		}
		if foreignKeys[i].TableName != foreignKeys[j].TableName {
			return foreignKeys[i].TableName < foreignKeys[j].TableName
		}
		return foreignKeys[i].Name < foreignKeys[j].Name
	})
	if err := writeWithProgress("Foreign Keys", "foreign keys", foreignKeys, func(constraint models.TableConstraint) string {
		return constraint.SchemaName + "." + constraint.TableName + "." + constraint.Name
	}, func(constraint models.TableConstraint) error {
		file := filepath.ToSlash(filepath.Join("ForeignKeys", fileComponent(constraint.SchemaName), fileComponent(constraint.TableName), fileComponent(constraint.Name)+".sql"))
		if err := writeSQL(filepath.Join(directory, filepath.FromSlash(file)), CreateForeignKeySQL(constraint)); err != nil {
			return err
		}
		order = append(order, schemaStep(file, constraint.Name, "pg_constraint", constraint.OID, "post_data"))
		return nil
	}); err != nil {
		return err
	}
	if err := writeWithProgress("Partitions", "partitions", partitions, func(partition models.Partition) string { return partition.SchemaName + "." + partition.Name }, func(partition models.Partition) error {
		file := filepath.ToSlash(filepath.Join("Partitions", fileComponent(partition.SchemaName), fileComponent(partition.Name)+".sql"))
		if err := writeSQL(filepath.Join(directory, filepath.FromSlash(file)), CreatePartitionSQL(partition)); err != nil {
			return err
		}
		order = append(order, schemaStep(file, partition.SchemaName+"."+partition.Name, "pg_class", partition.OID, preData))
		table := models.Table{OID: partition.OID, SchemaName: partition.SchemaName, Name: partition.Name, Comment: partition.Comment, HasComment: partition.HasComment}
		return writePostgreSQLTableExtras(directory, &order, table, columnsByTable[partition.OID], constraintsByTable[partition.OID])
	}); err != nil {
		return err
	}
	serverSet := map[string]struct{}{}
	if err := writeWithProgress("Foreign Tables", "foreign tables", foreignTables, func(table models.ForeignTable) string { return table.SchemaName + "." + table.Name }, func(table models.ForeignTable) error {
		file := filepath.ToSlash(filepath.Join("ForeignTables", fileComponent(table.SchemaName), fileComponent(table.Name)+".sql"))
		if err := writeSQL(filepath.Join(directory, filepath.FromSlash(file)), CreateForeignTableSQL(table)); err != nil {
			return err
		}
		order = append(order, schemaStep(file, table.SchemaName+"."+table.Name, "pg_class", table.OID, "pre_data"))
		serverSet[table.ServerName] = struct{}{}
		return nil
	}); err != nil {
		return err
	}
	if len(serverSet) > 0 {
		servers := make([]string, 0, len(serverSet))
		for server := range serverSet {
			servers = append(servers, server)
		}
		sort.Strings(servers)
		if err := writeJSON(filepath.Join(directory, "ForeignServers.json"), servers); err != nil {
			return err
		}
	}
	if err := writeWithProgress("Views", "views", views, func(view models.View) string { return view.SchemaName + "." + view.Name }, func(view models.View) error {
		directoryName := "Views"
		if view.Kind == "m" {
			directoryName = "MaterializedViews"
		}
		file := filepath.ToSlash(filepath.Join(directoryName, fileComponent(view.SchemaName), fileComponent(view.Name)+".sql"))
		if err := writeSQL(filepath.Join(directory, filepath.FromSlash(file)), CreateViewSQL(view)); err != nil {
			return err
		}
		order = append(order, schemaStep(file, view.SchemaName+"."+view.Name, "pg_class", view.OID, "pre_data"))
		if view.Kind == "m" && view.IsPopulated {
			refreshFile := filepath.ToSlash(filepath.Join("MaterializedViewRefresh", fileComponent(view.SchemaName), fileComponent(view.Name)+".sql"))
			qualified := database.QuotePostgreSQLIdentifier(view.SchemaName) + "." + database.QuotePostgreSQLIdentifier(view.Name)
			if err := writeSQL(filepath.Join(directory, filepath.FromSlash(refreshFile)), "REFRESH MATERIALIZED VIEW "+qualified+";"); err != nil {
				return err
			}
			step := dependentStep(refreshFile, view.SchemaName+"."+view.Name+" refresh", "post_data", address("pg_class", view.OID))
			step.RefreshOf = address("pg_class", view.OID)
			order = append(order, step)
		}
		return nil
	}); err != nil {
		return err
	}
	if len(routines) == 0 {
		if err := writeWithProgress("Functions", "functions", []models.Routine{}, func(models.Routine) string { return "" }, func(models.Routine) error { return nil }); err != nil {
			return err
		}
		if err := writeWithProgress("Procedures", "procedures", []models.Routine{}, func(models.Routine) string { return "" }, func(models.Routine) error { return nil }); err != nil {
			return err
		}
	}
	if err := writeWithProgress("Triggers", "triggers", triggers, func(trigger models.Trigger) string {
		return trigger.SchemaName + "." + trigger.TableName + "." + trigger.Name
	}, func(trigger models.Trigger) error {
		file := filepath.ToSlash(filepath.Join("Triggers", fileComponent(trigger.SchemaName), fileComponent(trigger.TableName), fileComponent(trigger.Name)+".sql"))
		if err := writeSQL(filepath.Join(directory, filepath.FromSlash(file)), CreateTriggerSQL(trigger)); err != nil {
			return err
		}
		order = append(order, schemaStep(file, trigger.SchemaName+"."+trigger.TableName+"."+trigger.Name, "pg_trigger", trigger.OID, "post_data"))
		if stateSQL := TriggerStateSQL(trigger); stateSQL != "" {
			stateFile := filepath.ToSlash(filepath.Join("TriggerStates", fileComponent(trigger.SchemaName), fileComponent(trigger.TableName), fileComponent(trigger.Name)+".sql"))
			if err := writeSQL(filepath.Join(directory, filepath.FromSlash(stateFile)), stateSQL); err != nil {
				return err
			}
			order = append(order, dependentStep(stateFile, trigger.SchemaName+"."+trigger.TableName+"."+trigger.Name+" state", "post_data", address("pg_trigger", trigger.OID)))
		}
		return nil
	}); err != nil {
		return err
	}
	if err := writeWithProgress("Indexes", "indexes", indexes, func(index models.Index) string { return index.SchemaName + "." + index.Name }, func(index models.Index) error {
		file := filepath.ToSlash(filepath.Join("Indexes", fileComponent(index.SchemaName), fileComponent(index.TableName), fileComponent(index.Name)+".sql"))
		if err := writeSQL(filepath.Join(directory, filepath.FromSlash(file)), CreateIndexSQL(index)); err != nil {
			return err
		}
		order = append(order, schemaStep(file, index.SchemaName+"."+index.Name, "pg_class", index.OID, "post_data"))
		return nil
	}); err != nil {
		return err
	}
	order, err = planPostgreSQLRunOrder(db, order)
	if err != nil {
		return fmt.Errorf("plan PostgreSQL schema run order: %w", err)
	}
	return writeJSON(filepath.Join(directory, "RunOrder.json"), order)
}

func appendRoutine(directory string, order *models.RunOrder, routine models.Routine) error {
	signatureHash := sha256.Sum256([]byte(routine.IdentityArguments))
	fileName := fileComponent(routine.Name) + "." + hex.EncodeToString(signatureHash[:8]) + ".sql"
	file := filepath.ToSlash(filepath.Join(RoutineDirectory(routine), fileComponent(routine.SchemaName), fileName))
	if err := writeSQL(filepath.Join(directory, filepath.FromSlash(file)), CreateRoutineSQL(routine)); err != nil {
		return err
	}
	name := routine.SchemaName + "." + routine.Name + "(" + routine.IdentityArguments + ")"
	*order = append(*order, schemaStep(file, name, "pg_proc", routine.OID, "pre_data"))
	return nil
}

func writeWithProgress[T any](prefix, noun string, items []T, label func(T) string, write func(T) error) error {
	if len(items) == 0 {
		progress := spinner.New(prefix, "Scripting "+noun)
		progress.Stop("No " + noun + " scripted")
		return nil
	}
	progress := spinner.New(prefix, "Scripting "+noun)
	for index, item := range items {
		progress.Update(fmt.Sprintf("[%d/%d] %s", index+1, len(items), label(item)))
		if err := write(item); err != nil {
			progress.Stop("Failed")
			return err
		}
	}
	progress.Stop(fmt.Sprintf("%d %s scripted", len(items), noun))
	return nil
}

func writePostgreSQLTable(directory string, order *models.RunOrder, table models.Table, columns map[uint32][]models.Column, constraints map[uint32][]models.TableConstraint) error {
	file := filepath.ToSlash(filepath.Join("Tables", fileComponent(table.SchemaName), fileComponent(table.Name)+".sql"))
	tableColumns := append([]models.Column(nil), columns[table.OID]...)
	for i := range tableColumns {
		if tableColumns[i].IdentityMode == "" && tableColumns[i].GeneratedMode == "" {
			tableColumns[i].DefaultExpression = ""
		}
	}
	if err := writeSQL(filepath.Join(directory, filepath.FromSlash(file)), CreateTableSQL(table, tableColumns, nil)); err != nil {
		return err
	}
	*order = append(*order, schemaStep(file, table.SchemaName+"."+table.Name, "pg_class", table.OID, "pre_data"))
	return writePostgreSQLTableExtras(directory, order, table, columns[table.OID], constraints[table.OID])
}

func writePostgreSQLTableExtras(directory string, order *models.RunOrder, table models.Table, columns []models.Column, constraints []models.TableConstraint) error {
	for _, constraint := range constraints {
		if constraint.Kind == "f" {
			continue
		}
		constraintFile := filepath.ToSlash(filepath.Join("Constraints", fileComponent(table.SchemaName), fileComponent(table.Name), fileComponent(constraint.Name)+".sql"))
		if err := writeSQL(filepath.Join(directory, filepath.FromSlash(constraintFile)), CreateForeignKeySQL(constraint)); err != nil {
			return err
		}
		step := schemaStep(constraintFile, table.SchemaName+"."+table.Name+"."+constraint.Name, "pg_constraint", constraint.OID, preData)
		step.Requires = append(step.Requires, address("pg_class", table.OID))
		*order = append(*order, step)
	}
	for _, column := range columns {
		if column.IdentityMode != "" || column.GeneratedMode != "" || (column.DefaultExpression == "" && column.ParentDefaultExpression == "") {
			continue
		}
		defaultFile := filepath.ToSlash(filepath.Join("ColumnDefaults", fileComponent(table.SchemaName), fileComponent(table.Name), fileComponent(column.Name)+".sql"))
		qualified := database.QuotePostgreSQLIdentifier(table.SchemaName) + "." + database.QuotePostgreSQLIdentifier(table.Name)
		sql := "ALTER TABLE ONLY " + qualified + " ALTER COLUMN " + database.QuotePostgreSQLIdentifier(column.Name)
		if column.DefaultExpression == "" {
			sql += " DROP DEFAULT;"
		} else {
			sql += " SET DEFAULT " + column.DefaultExpression + ";"
		}
		if err := writeSQL(filepath.Join(directory, filepath.FromSlash(defaultFile)), sql); err != nil {
			return err
		}
		step := dependentStep(defaultFile, table.SchemaName+"."+table.Name+"."+column.Name+" default", preData, address("pg_class", table.OID))
		if column.DefaultOID != 0 {
			step.Address = address("pg_attrdef", column.DefaultOID)
		}
		if column.ParentDefaultOID != 0 {
			step.Requires = append(step.Requires, address("pg_attrdef", column.ParentDefaultOID))
		}
		*order = append(*order, step)
	}
	for _, comment := range TableCommentsSQL(table, columns) {
		commentFile := filepath.ToSlash(filepath.Join("Comments", comment.FileName))
		if err := writeSQL(filepath.Join(directory, filepath.FromSlash(commentFile)), comment.SQL); err != nil {
			return err
		}
		*order = append(*order, dependentStep(commentFile, comment.Name, preData, address("pg_class", table.OID)))
	}
	return nil
}

func writeRoutinesWithProgress(directory string, order *models.RunOrder, routines []models.Routine) error {
	if len(routines) == 0 {
		return nil
	}
	prefix, noun := "Routines", "routines"
	allFunctions, allProcedures := true, true
	for _, routine := range routines {
		allFunctions = allFunctions && routine.Kind == "f"
		allProcedures = allProcedures && routine.Kind == "p"
	}
	if allFunctions {
		prefix, noun = "Functions", "functions"
	} else if allProcedures {
		prefix, noun = "Procedures", "procedures"
	}
	return writeWithProgress(prefix, noun, routines, func(routine models.Routine) string {
		return routine.SchemaName + "." + routine.Name + "(" + routine.IdentityArguments + ")"
	}, func(routine models.Routine) error { return appendRoutine(directory, order, routine) })
}

func fileComponent(value string) string {
	const hex = "0123456789ABCDEF"
	var encoded strings.Builder
	for i := 0; i < len(value); i++ {
		b := value[i]
		if (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_' || b == '-' {
			encoded.WriteByte(b)
			continue
		}
		encoded.WriteByte('%')
		encoded.WriteByte(hex[b>>4])
		encoded.WriteByte(hex[b&0x0F])
	}
	result := encoded.String()
	return result
}

func writeSQL(path string, sql string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(sql+"\n"), 0o644)
}

func writeJSON(path string, value any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	contents, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(contents, '\n'), 0o644)
}
