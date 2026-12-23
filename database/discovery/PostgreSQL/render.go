package postgresql

import (
	"blueprint/database"
	"blueprint/database/discovery/PostgreSQL/models"
	"fmt"
	"path/filepath"
	"strings"
)

func CreateSchemaSQL(schema models.Schema) string {
	return "CREATE SCHEMA IF NOT EXISTS " + database.QuotePostgreSQLIdentifier(schema.Name) + ";"
}

func CreateSequenceSQL(sequence models.Sequence) string {
	return fmt.Sprintf("CREATE SEQUENCE %s.%s\n    AS %s\n    INCREMENT BY %s\n    MINVALUE %s\n    MAXVALUE %s\n    START WITH %s\n    CACHE %s\n    %s;",
		database.QuotePostgreSQLIdentifier(sequence.SchemaName),
		database.QuotePostgreSQLIdentifier(sequence.Name),
		sequence.DataType,
		sequence.IncrementBy,
		sequence.MinValue,
		sequence.MaxValue,
		sequence.StartValue,
		sequence.CacheSize,
		sequenceCycleSQL(sequence.Cycles))
}

func CreateTypeSQL(typ models.Type) string {
	name := database.QuotePostgreSQLIdentifier(typ.SchemaName) + "." + database.QuotePostgreSQLIdentifier(typ.Name)
	switch typ.Kind {
	case "d":
		definition := "CREATE DOMAIN " + name + " AS " + typ.BaseType
		if typ.DefaultExpression != "" {
			definition += " DEFAULT " + typ.DefaultExpression
		}
		if typ.NotNull {
			definition += " NOT NULL"
		}
		if typ.DomainChecks != "" {
			definition += "\n    " + typ.DomainChecks
		}
		return definition + ";"
	case "e":
		labels := make([]string, 0, len(typ.EnumLabels))
		for _, label := range typ.EnumLabels {
			labels = append(labels, database.QuotePostgreSQLLiteral(label))
		}
		return "CREATE TYPE " + name + " AS ENUM (" + strings.Join(labels, ", ") + ");"
	case "c":
		attributes := make([]string, 0, len(typ.Attributes))
		for _, attribute := range typ.Attributes {
			definition := "    " + database.QuotePostgreSQLIdentifier(attribute.Name) + " " + attribute.DataType
			if attribute.Collation != "" {
				definition += " COLLATE " + attribute.Collation
			}
			attributes = append(attributes, definition)
		}
		return "CREATE TYPE " + name + " AS (\n" + strings.Join(attributes, ",\n") + "\n);"
	case "r":
		options := []string{"SUBTYPE = " + typ.RangeSubtype}
		if typ.SubtypeOpclass != "" {
			options = append(options, "SUBTYPE_OPCLASS = "+typ.SubtypeOpclass)
		}
		if typ.RangeCollation != "" {
			options = append(options, "COLLATION = "+typ.RangeCollation)
		}
		if typ.CanonicalFunction != "" {
			options = append(options, "CANONICAL = "+typ.CanonicalFunction)
		}
		if typ.SubtypeDiffFunction != "" {
			options = append(options, "SUBTYPE_DIFF = "+typ.SubtypeDiffFunction)
		}
		if typ.MultirangeName != "" {
			options = append(options, "MULTIRANGE_TYPE_NAME = "+database.QuotePostgreSQLIdentifier(typ.MultirangeName))
		}
		return "CREATE TYPE " + name + " AS RANGE (\n    " + strings.Join(options, ",\n    ") + "\n);"
	default:
		return ""
	}
}

func CreateTableSQL(table models.Table, columns []models.Column, constraints []models.TableConstraint) string {
	definitions := make([]string, 0, len(columns)+len(constraints))
	for _, column := range columns {
		definition := "    " + database.QuotePostgreSQLIdentifier(column.Name) + " " + column.DataType
		if column.Collation != "" {
			definition += " COLLATE " + column.Collation
		}
		if column.IdentityMode != "" {
			definition += " GENERATED " + column.IdentityMode + " AS IDENTITY"
			options := make([]string, 0, 6)
			if column.IdentitySequenceName != "" {
				options = append(options, "SEQUENCE NAME "+database.QuotePostgreSQLIdentifier(column.IdentitySequenceSchema)+"."+database.QuotePostgreSQLIdentifier(column.IdentitySequenceName))
			}
			if column.IdentityStart != "" {
				options = append(options, "START WITH "+column.IdentityStart)
			}
			if column.IdentityIncrement != "" {
				options = append(options, "INCREMENT BY "+column.IdentityIncrement)
			}
			if column.IdentityMin != "" {
				options = append(options, "MINVALUE "+column.IdentityMin)
			}
			if column.IdentityMax != "" {
				options = append(options, "MAXVALUE "+column.IdentityMax)
			}
			if column.IdentityCache != "" {
				options = append(options, "CACHE "+column.IdentityCache)
			}
			if column.IdentityCycles {
				options = append(options, "CYCLE")
			} else {
				options = append(options, "NO CYCLE")
			}
			if len(options) > 0 {
				definition += " (" + strings.Join(options, " ") + ")"
			}
		} else if column.GeneratedMode != "" {
			definition += " GENERATED ALWAYS AS (" + column.GeneratedExpr + ") " + generatedStorage(column.GeneratedMode)
		} else if column.DefaultExpression != "" {
			definition += " DEFAULT " + column.DefaultExpression
		}
		if !column.Nullable {
			definition += " NOT NULL"
		}
		definitions = append(definitions, definition)
	}
	for _, constraint := range constraints {
		if constraint.Kind == "f" {
			continue
		}
		definitions = append(definitions, "    CONSTRAINT "+database.QuotePostgreSQLIdentifier(constraint.Name)+" "+constraint.Definition)
	}

	qualifiedTable := database.QuotePostgreSQLIdentifier(table.SchemaName) + "." + database.QuotePostgreSQLIdentifier(table.Name)
	statement := "CREATE TABLE " + qualifiedTable + " (\n" + strings.Join(definitions, ",\n") + "\n)"
	if table.PartitionKey != "" {
		statement += " PARTITION BY " + table.PartitionKey
	}
	return statement + ";"
}

func CreatePartitionSQL(partition models.Partition) string {
	name := database.QuotePostgreSQLIdentifier(partition.SchemaName) + "." + database.QuotePostgreSQLIdentifier(partition.Name)
	parent := database.QuotePostgreSQLIdentifier(partition.ParentSchema) + "." + database.QuotePostgreSQLIdentifier(partition.ParentName)
	bound := strings.TrimSpace(partition.Bound)
	if bound == "" {
		return ""
	}
	if bound != "DEFAULT" && !strings.HasPrefix(bound, "FOR VALUES") {
		bound = "FOR VALUES " + bound
	}
	statement := "CREATE TABLE " + name + " PARTITION OF " + parent + " " + bound
	if partition.PartitionKey != "" {
		statement += " PARTITION BY " + partition.PartitionKey
	}
	return statement + ";"
}

func CreateForeignTableSQL(table models.ForeignTable) string {
	name := database.QuotePostgreSQLIdentifier(table.SchemaName) + "." + database.QuotePostgreSQLIdentifier(table.Name)
	statement := "CREATE FOREIGN TABLE " + name + " (\n" + table.Columns + "\n) SERVER " + database.QuotePostgreSQLIdentifier(table.ServerName)
	if table.Options != "" {
		statement += " OPTIONS (" + table.Options + ")"
	}
	return statement + ";"
}

type CommentScript struct {
	FileName string
	Name     string
	SQL      string
}

func TableCommentsSQL(table models.Table, columns []models.Column) []CommentScript {
	qualifiedTable := database.QuotePostgreSQLIdentifier(table.SchemaName) + "." + database.QuotePostgreSQLIdentifier(table.Name)
	comments := make([]CommentScript, 0, len(columns)+1)
	if table.HasComment {
		comments = append(comments, CommentScript{
			FileName: filepath.Join(fileComponent(table.SchemaName), fileComponent(table.Name), "table.sql"),
			Name:     table.SchemaName + "." + table.Name + " comment",
			SQL:      "COMMENT ON TABLE " + qualifiedTable + " IS " + database.QuotePostgreSQLLiteral(table.Comment) + ";",
		})
	}
	for _, column := range columns {
		if !column.HasComment {
			continue
		}
		comments = append(comments, CommentScript{
			FileName: filepath.Join(fileComponent(table.SchemaName), fileComponent(table.Name), "columns", fileComponent(column.Name)+".sql"),
			Name:     table.SchemaName + "." + table.Name + "." + column.Name + " comment",
			SQL:      "COMMENT ON COLUMN " + qualifiedTable + "." + database.QuotePostgreSQLIdentifier(column.Name) + " IS " + database.QuotePostgreSQLLiteral(column.Comment) + ";",
		})
	}
	return comments
}

func CreateForeignKeySQL(constraint models.TableConstraint) string {
	qualifiedTable := database.QuotePostgreSQLIdentifier(constraint.SchemaName) + "." + database.QuotePostgreSQLIdentifier(constraint.TableName)
	return "ALTER TABLE " + qualifiedTable + " ADD CONSTRAINT " + database.QuotePostgreSQLIdentifier(constraint.Name) + " " + constraint.Definition + ";"
}

func CreateIndexSQL(index models.Index) string {
	definition := strings.TrimSpace(index.Definition)
	if strings.HasSuffix(definition, ";") {
		return definition
	}
	return definition + ";"
}

func CreateRoutineSQL(routine models.Routine) string {
	definition := strings.TrimSpace(routine.Definition)
	if strings.HasSuffix(definition, ";") {
		return definition
	}
	return definition + ";"
}

func CreateViewSQL(view models.View) string {
	qualifiedName := database.QuotePostgreSQLIdentifier(view.SchemaName) + "." + database.QuotePostgreSQLIdentifier(view.Name)
	columnList := ""
	if view.ColumnList != "" {
		columnList = " (" + view.ColumnList + ")"
	}
	if view.Kind == "m" {
		definition := "CREATE MATERIALIZED VIEW " + qualifiedName + columnList
		if view.AccessMethod != "" {
			definition += " USING " + database.QuotePostgreSQLIdentifier(view.AccessMethod)
		}
		if view.Options != "" {
			definition += " WITH (" + view.Options + ")"
		}
		if view.Tablespace != "" {
			definition += " TABLESPACE " + database.QuotePostgreSQLIdentifier(view.Tablespace)
		}
		definition += " AS\n" + strings.TrimSuffix(strings.TrimSpace(view.Definition), ";")
		return definition + "\nWITH NO DATA;"
	}
	definition := "CREATE OR REPLACE VIEW " + qualifiedName + columnList
	if view.Options != "" {
		definition += " WITH (" + view.Options + ")"
	}
	return definition + " AS\n" + strings.TrimSuffix(strings.TrimSpace(view.Definition), ";") + ";"
}

func CreateTriggerSQL(trigger models.Trigger) string {
	definition := strings.TrimSpace(trigger.Definition)
	if strings.HasSuffix(definition, ";") {
		return definition
	}
	return definition + ";"
}

func TriggerStateSQL(trigger models.Trigger) string {
	table := database.QuotePostgreSQLIdentifier(trigger.SchemaName) + "." + database.QuotePostgreSQLIdentifier(trigger.TableName)
	name := database.QuotePostgreSQLIdentifier(trigger.Name)
	switch trigger.Enabled {
	case "D":
		return "ALTER TABLE " + table + " DISABLE TRIGGER " + name + ";"
	case "R":
		return "ALTER TABLE " + table + " ENABLE REPLICA TRIGGER " + name + ";"
	case "A":
		return "ALTER TABLE " + table + " ENABLE ALWAYS TRIGGER " + name + ";"
	default:
		return ""
	}
}

func RoutineDirectory(routine models.Routine) string {
	if routine.Kind == "p" {
		return "Procedures"
	}
	return "Functions"
}

func generatedStorage(mode string) string {
	switch mode {
	case "v":
		return "VIRTUAL"
	default:
		return "STORED"
	}
}

func SequenceOwnershipSQL(sequence models.Sequence) string {
	if sequence.OwnerSchema == "" || sequence.OwnerTable == "" || sequence.OwnerColumn == "" {
		return ""
	}
	return fmt.Sprintf("ALTER SEQUENCE %s.%s OWNED BY %s.%s.%s;",
		database.QuotePostgreSQLIdentifier(sequence.SchemaName),
		database.QuotePostgreSQLIdentifier(sequence.Name),
		database.QuotePostgreSQLIdentifier(sequence.OwnerSchema),
		database.QuotePostgreSQLIdentifier(sequence.OwnerTable),
		database.QuotePostgreSQLIdentifier(sequence.OwnerColumn))
}

func sequenceCycleSQL(cycles bool) string {
	if cycles {
		return "CYCLE"
	}
	return "NO CYCLE"
}

func SequenceRunOrder(sequence models.Sequence) string {
	return strings.Join([]string{sequence.SchemaName, sequence.Name}, ".")
}
