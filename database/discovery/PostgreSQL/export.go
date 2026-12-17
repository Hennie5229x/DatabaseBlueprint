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
			return exportTableData(tx, directory)
		}
		return nil
	})
}

func exportTableData(db *gorm.DB, directory string) error {
	sequences, err := queries.Sequences(db)
	if err != nil {
		return fmt.Errorf("discover PostgreSQL sequences for data export: %w", err)
	}
	sequenceStates := make([]models.SequenceState, 0, len(sequences))
	if err := writeWithProgress("Sequence Data", "sequence states", sequences, func(sequence models.Sequence) string { return sequence.SchemaName + "." + sequence.Name }, func(sequence models.Sequence) error {
		qualified := database.QuotePostgreSQLIdentifier(sequence.SchemaName) + "." + database.QuotePostgreSQLIdentifier(sequence.Name)
		var state models.SequenceState
		state.SchemaName, state.Name = sequence.SchemaName, sequence.Name
		if err := db.Raw("SELECT last_value::text AS last_value, is_called FROM " + qualified).Scan(&state).Error; err != nil {
			return fmt.Errorf("read sequence state for %s.%s: %w", sequence.SchemaName, sequence.Name, err)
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
	order, deferConstraints, err := orderDataTables(tables, dependencies)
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

func orderDataTables(tables []models.Table, dependencies []queries.DataDependency) ([]models.Table, bool, error) {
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
	typeDependencies, err := queries.TypeDependencies(db)
	if err != nil {
		return fmt.Errorf("discover PostgreSQL type dependencies: %w", err)
	}
	types, err = orderTypes(types, typeDependencies)
	if err != nil {
		return err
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
	routineDependencies, err := queries.RoutineDependencies(db)
	if err != nil {
		return fmt.Errorf("discover PostgreSQL routine dependencies: %w", err)
	}
	preTableRoutines, postTableRoutines, postViewRoutines, err := orderRoutines(routines, routineDependencies)
	if err != nil {
		return err
	}
	views, err := queries.Views(db)
	if err != nil {
		return fmt.Errorf("discover PostgreSQL views: %w", err)
	}
	viewDependencies, err := queries.ViewDependencies(db)
	if err != nil {
		return fmt.Errorf("discover PostgreSQL view dependencies: %w", err)
	}
	views, err = orderViews(views, viewDependencies)
	if err != nil {
		return err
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

	order := make(models.RunOrder, 0, len(schemas)+len(types)+len(sequences)*2+len(preTableRoutines)+len(postTableRoutines)+len(postViewRoutines)+len(tables)+len(constraints)+len(views)+len(triggers)+len(indexes)*2)
	if err := writeWithProgress("Schemas", "schemas", schemas, func(schema models.Schema) string { return schema.Name }, func(schema models.Schema) error {
		file := filepath.ToSlash(filepath.Join("Schemas", fileComponent(schema.Name)+".sql"))
		if err := writeSQL(filepath.Join(directory, filepath.FromSlash(file)), CreateSchemaSQL(schema)); err != nil {
			return err
		}
		order = append(order, models.RunOrderObject{File: file, Name: schema.Name, Order: len(order) + 1})
		return nil
	}); err != nil {
		return err
	}
	if err := writeWithProgress("Data Types", "types", types, func(typ models.Type) string { return typ.SchemaName + "." + typ.Name }, func(typ models.Type) error {
		file := filepath.ToSlash(filepath.Join("Types", fileComponent(typ.SchemaName), fileComponent(typ.Name)+".sql"))
		if err := writeSQL(filepath.Join(directory, filepath.FromSlash(file)), CreateTypeSQL(typ)); err != nil {
			return err
		}
		order = append(order, models.RunOrderObject{File: file, Name: typ.SchemaName + "." + typ.Name, Order: len(order) + 1})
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
		order = append(order, models.RunOrderObject{File: file, Name: SequenceRunOrder(sequence), Order: len(order) + 1})
		if ownership := SequenceOwnershipSQL(sequence); ownership != "" {
			ownerFile := filepath.ToSlash(filepath.Join("SequenceOwnership", fileComponent(sequence.SchemaName), fileComponent(sequence.Name)+".sql"))
			if err := writeSQL(filepath.Join(directory, filepath.FromSlash(ownerFile)), ownership); err != nil {
				return err
			}
			order = append(order, models.RunOrderObject{File: ownerFile, Name: SequenceRunOrder(sequence) + " ownership", Order: len(order) + 1})
		}
		return nil
	}); err != nil {
		return err
	}
	if err := writeRoutinesWithProgress(directory, &order, preTableRoutines); err != nil {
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
		order = append(order, models.RunOrderObject{File: file, Name: constraint.Name, Order: len(order) + 1})
		return nil
	}); err != nil {
		return err
	}
	if err := writeWithProgress("Partitions", "partitions", partitions, func(partition models.Partition) string { return partition.SchemaName + "." + partition.Name }, func(partition models.Partition) error {
		file := filepath.ToSlash(filepath.Join("Partitions", fileComponent(partition.SchemaName), fileComponent(partition.Name)+".sql"))
		if err := writeSQL(filepath.Join(directory, filepath.FromSlash(file)), CreatePartitionSQL(partition)); err != nil {
			return err
		}
		order = append(order, models.RunOrderObject{File: file, Name: partition.SchemaName + "." + partition.Name, Order: len(order) + 1})
		return nil
	}); err != nil {
		return err
	}
	serverSet := map[string]struct{}{}
	if err := writeWithProgress("Foreign Tables", "foreign tables", foreignTables, func(table models.ForeignTable) string { return table.SchemaName + "." + table.Name }, func(table models.ForeignTable) error {
		file := filepath.ToSlash(filepath.Join("ForeignTables", fileComponent(table.SchemaName), fileComponent(table.Name)+".sql"))
		if err := writeSQL(filepath.Join(directory, filepath.FromSlash(file)), CreateForeignTableSQL(table)); err != nil {
			return err
		}
		order = append(order, models.RunOrderObject{File: file, Name: table.SchemaName + "." + table.Name, Order: len(order) + 1})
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
	if err := writeRoutinesWithProgress(directory, &order, postTableRoutines); err != nil {
		return err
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
		order = append(order, models.RunOrderObject{File: file, Name: view.SchemaName + "." + view.Name, Order: len(order) + 1})
		return nil
	}); err != nil {
		return err
	}
	if err := writeRoutinesWithProgress(directory, &order, postViewRoutines); err != nil {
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
		order = append(order, models.RunOrderObject{File: file, Name: trigger.SchemaName + "." + trigger.TableName + "." + trigger.Name, Order: len(order) + 1})
		if stateSQL := TriggerStateSQL(trigger); stateSQL != "" {
			stateFile := filepath.ToSlash(filepath.Join("TriggerStates", fileComponent(trigger.SchemaName), fileComponent(trigger.TableName), fileComponent(trigger.Name)+".sql"))
			if err := writeSQL(filepath.Join(directory, filepath.FromSlash(stateFile)), stateSQL); err != nil {
				return err
			}
			order = append(order, models.RunOrderObject{File: stateFile, Name: trigger.SchemaName + "." + trigger.TableName + "." + trigger.Name + " state", Order: len(order) + 1})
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
		order = append(order, models.RunOrderObject{File: file, Name: index.SchemaName + "." + index.Name, Order: len(order) + 1})
		return nil
	}); err != nil {
		return err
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
	*order = append(*order, models.RunOrderObject{File: file, Name: name, Order: len(*order) + 1})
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
	if err := writeSQL(filepath.Join(directory, filepath.FromSlash(file)), CreateTableSQL(table, columns[table.OID], constraints[table.OID])); err != nil {
		return err
	}
	*order = append(*order, models.RunOrderObject{File: file, Name: table.SchemaName + "." + table.Name, Order: len(*order) + 1})
	for _, comment := range TableCommentsSQL(table, columns[table.OID]) {
		commentFile := filepath.ToSlash(filepath.Join("Comments", comment.FileName))
		if err := writeSQL(filepath.Join(directory, filepath.FromSlash(commentFile)), comment.SQL); err != nil {
			return err
		}
		*order = append(*order, models.RunOrderObject{File: commentFile, Name: comment.Name, Order: len(*order) + 1})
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

func orderRoutines(routines []models.Routine, dependencies []models.RoutineDependency) ([]models.Routine, []models.Routine, []models.Routine, error) {
	routineByOID := make(map[uint32]models.Routine, len(routines))
	dependencySet := make(map[uint32]map[uint32]struct{}, len(routines))
	dependents := make(map[uint32][]uint32, len(routines))
	phase := make(map[uint32]int, len(routines))
	for _, routine := range routines {
		routineByOID[routine.OID] = routine
		dependencySet[routine.OID] = make(map[uint32]struct{})
		if routine.HasTableDependencies || routine.IsTriggerFunction {
			phase[routine.OID] = 1
		}
		if routine.HasViewDependencies {
			phase[routine.OID] = 2
		}
	}
	for _, dependency := range dependencies {
		if _, exists := routineByOID[dependency.RoutineOID]; !exists {
			continue
		}
		if _, exists := routineByOID[dependency.DependsOnOID]; !exists || dependency.RoutineOID == dependency.DependsOnOID {
			continue
		}
		if _, exists := dependencySet[dependency.RoutineOID][dependency.DependsOnOID]; exists {
			continue
		}
		dependencySet[dependency.RoutineOID][dependency.DependsOnOID] = struct{}{}
		dependents[dependency.DependsOnOID] = append(dependents[dependency.DependsOnOID], dependency.RoutineOID)
	}
	ready := make([]models.Routine, 0)
	for _, routine := range routines {
		if len(dependencySet[routine.OID]) == 0 {
			ready = append(ready, routine)
		}
	}
	less := func(i, j int) bool {
		if ready[i].SchemaName != ready[j].SchemaName {
			return ready[i].SchemaName < ready[j].SchemaName
		}
		if ready[i].Name != ready[j].Name {
			return ready[i].Name < ready[j].Name
		}
		return ready[i].IdentityArguments < ready[j].IdentityArguments
	}
	sort.Slice(ready, less)
	ordered := make([]models.Routine, 0, len(routines))
	for len(ready) > 0 {
		current := ready[0]
		ready = ready[1:]
		ordered = append(ordered, current)
		for _, dependentOID := range dependents[current.OID] {
			if phase[current.OID] > phase[dependentOID] {
				phase[dependentOID] = phase[current.OID]
			}
			delete(dependencySet[dependentOID], current.OID)
			if len(dependencySet[dependentOID]) == 0 {
				ready = append(ready, routineByOID[dependentOID])
				sort.Slice(ready, less)
			}
		}
	}
	if len(ordered) != len(routines) {
		return nil, nil, nil, fmt.Errorf("PostgreSQL routine dependency cycle detected")
	}
	preTable := make([]models.Routine, 0, len(ordered))
	postTable := make([]models.Routine, 0)
	postView := make([]models.Routine, 0)
	for _, routine := range ordered {
		if phase[routine.OID] == 2 {
			postView = append(postView, routine)
		} else if phase[routine.OID] == 1 {
			postTable = append(postTable, routine)
		} else {
			preTable = append(preTable, routine)
		}
	}
	return preTable, postTable, postView, nil
}

func orderViews(views []models.View, dependencies []models.ViewDependency) ([]models.View, error) {
	viewByOID := make(map[uint32]models.View, len(views))
	dependencySet := make(map[uint32]map[uint32]struct{}, len(views))
	dependents := make(map[uint32][]uint32, len(views))
	for _, view := range views {
		viewByOID[view.OID] = view
		dependencySet[view.OID] = make(map[uint32]struct{})
	}
	for _, dependency := range dependencies {
		if _, exists := viewByOID[dependency.ViewOID]; !exists {
			continue
		}
		if _, exists := viewByOID[dependency.DependsOnOID]; !exists || dependency.ViewOID == dependency.DependsOnOID {
			continue
		}
		if _, exists := dependencySet[dependency.ViewOID][dependency.DependsOnOID]; exists {
			continue
		}
		dependencySet[dependency.ViewOID][dependency.DependsOnOID] = struct{}{}
		dependents[dependency.DependsOnOID] = append(dependents[dependency.DependsOnOID], dependency.ViewOID)
	}
	ready := make([]models.View, 0)
	for _, view := range views {
		if len(dependencySet[view.OID]) == 0 {
			ready = append(ready, view)
		}
	}
	less := func(i, j int) bool {
		if ready[i].SchemaName != ready[j].SchemaName {
			return ready[i].SchemaName < ready[j].SchemaName
		}
		return ready[i].Name < ready[j].Name
	}
	sort.Slice(ready, less)
	ordered := make([]models.View, 0, len(views))
	for len(ready) > 0 {
		current := ready[0]
		ready = ready[1:]
		ordered = append(ordered, current)
		for _, dependentOID := range dependents[current.OID] {
			delete(dependencySet[dependentOID], current.OID)
			if len(dependencySet[dependentOID]) == 0 {
				ready = append(ready, viewByOID[dependentOID])
				sort.Slice(ready, less)
			}
		}
	}
	if len(ordered) != len(views) {
		return nil, fmt.Errorf("PostgreSQL view dependency cycle detected")
	}
	return ordered, nil
}

func orderTypes(types []models.Type, dependencies []models.TypeDependency) ([]models.Type, error) {
	typeByOID := make(map[uint32]models.Type, len(types))
	dependencySet := make(map[uint32]map[uint32]struct{}, len(types))
	dependents := make(map[uint32][]uint32, len(types))
	for _, typ := range types {
		typeByOID[typ.OID] = typ
		dependencySet[typ.OID] = make(map[uint32]struct{})
	}
	for _, dependency := range dependencies {
		if _, exists := typeByOID[dependency.TypeOID]; !exists {
			continue
		}
		if _, exists := typeByOID[dependency.DependsOnOID]; !exists || dependency.TypeOID == dependency.DependsOnOID {
			continue
		}
		dependencySet[dependency.TypeOID][dependency.DependsOnOID] = struct{}{}
		dependents[dependency.DependsOnOID] = append(dependents[dependency.DependsOnOID], dependency.TypeOID)
	}
	ready := make([]models.Type, 0)
	for _, typ := range types {
		if len(dependencySet[typ.OID]) == 0 {
			ready = append(ready, typ)
		}
	}
	less := func(i, j int) bool {
		if ready[i].SchemaName != ready[j].SchemaName {
			return ready[i].SchemaName < ready[j].SchemaName
		}
		return ready[i].Name < ready[j].Name
	}
	sort.Slice(ready, less)
	ordered := make([]models.Type, 0, len(types))
	for len(ready) > 0 {
		current := ready[0]
		ready = ready[1:]
		ordered = append(ordered, current)
		for _, dependentOID := range dependents[current.OID] {
			delete(dependencySet[dependentOID], current.OID)
			if len(dependencySet[dependentOID]) == 0 {
				ready = append(ready, typeByOID[dependentOID])
				sort.Slice(ready, less)
			}
		}
	}
	if len(ordered) != len(types) {
		return nil, fmt.Errorf("PostgreSQL type dependency cycle detected")
	}
	return ordered, nil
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
