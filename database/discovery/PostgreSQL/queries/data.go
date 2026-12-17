package queries

import (
	"blueprint/database"
	"gorm.io/gorm"
	"strings"
)

type TableDataRow struct {
	Statement string
	KeyValues string
}

func TableDataStatements(db *gorm.DB, schema, table string, offset, limit int) ([]TableDataRow, error) {
	var columns []struct {
		Name      string
		Type      string
		Generated string
		Identity  string
	}
	err := db.Raw(`SELECT a.attname AS name, format_type(a.atttypid, a.atttypmod) AS type, a.attgenerated AS generated, a.attidentity AS identity
		FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace JOIN pg_attribute a ON a.attrelid=c.oid
		WHERE n.nspname=? AND c.relname=? AND a.attnum>0 AND NOT a.attisdropped ORDER BY a.attnum`, schema, table).Scan(&columns).Error
	if err != nil {
		return nil, err
	}
	var primaryKeys []string
	if err := db.Raw(`SELECT a.attname FROM pg_index i
		JOIN pg_class c ON c.oid = i.indrelid JOIN pg_namespace n ON n.oid = c.relnamespace
		CROSS JOIN LATERAL unnest(i.indkey) WITH ORDINALITY AS k(attnum, ordinal)
		JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum = k.attnum
		WHERE n.nspname = ? AND c.relname = ? AND i.indisprimary AND k.ordinal <= i.indnkeyatts
		ORDER BY k.ordinal`, schema, table).Scan(&primaryKeys).Error; err != nil {
		return nil, err
	}
	insertColumns, valueExpressions := make([]string, 0, len(columns)), make([]string, 0, len(columns))
	identity := false
	for _, column := range columns {
		if column.Generated != "" {
			continue
		}
		insertColumns = append(insertColumns, database.QuotePostgreSQLIdentifier(column.Name))
		valueExpressions = append(valueExpressions, "format('%L', src."+database.QuotePostgreSQLIdentifier(column.Name)+") || "+database.QuotePostgreSQLLiteral("::"+column.Type))
		identity = identity || column.Identity == "a"
	}
	if len(insertColumns) == 0 {
		return nil, nil
	}
	values := strings.Join(valueExpressions, " || ', ' || ")
	identityClause := ""
	if identity {
		identityClause = "OVERRIDING SYSTEM VALUE "
	}
	qualified := database.QuotePostgreSQLIdentifier(schema) + "." + database.QuotePostgreSQLIdentifier(table)
	prefix := "INSERT INTO " + qualified + " (" + strings.Join(insertColumns, ", ") + ") " + identityClause + "VALUES ("
	keyExpression := "''"
	if len(primaryKeys) > 0 {
		parts := make([]string, 0, len(primaryKeys))
		for _, key := range primaryKeys {
			parts = append(parts, "src."+database.QuotePostgreSQLIdentifier(key)+"::text")
		}
		keyExpression = "json_build_array(" + strings.Join(parts, ", ") + ")::text"
	}
	query := "SELECT " + database.QuotePostgreSQLLiteral(prefix) + " || " + values + " || ');' AS statement, " + keyExpression + " AS key_values FROM " + qualified + " AS src ORDER BY tableoid, ctid OFFSET ? LIMIT ?"
	var statements []TableDataRow
	err = db.Raw(query, offset, limit).Scan(&statements).Error
	return statements, err
}

type DataDependency struct {
	TableSchema      string
	TableName        string
	ReferencedSchema string
	ReferencedName   string
	Deferrable       bool
}

func DataDependencies(db *gorm.DB) ([]DataDependency, error) {
	var dependencies []DataDependency
	err := db.Raw(`SELECT ns.nspname AS table_schema, t.relname AS table_name, rn.nspname AS referenced_schema, r.relname AS referenced_name, con.condeferrable AS deferrable
		FROM pg_constraint con JOIN pg_class t ON t.oid=con.conrelid JOIN pg_namespace ns ON ns.oid=t.relnamespace
		JOIN pg_class r ON r.oid=con.confrelid JOIN pg_namespace rn ON rn.oid=r.relnamespace
		WHERE con.contype='f' AND ns.nspname <> 'information_schema' AND ns.nspname !~ '^pg_'`).Scan(&dependencies).Error
	return dependencies, err
}
