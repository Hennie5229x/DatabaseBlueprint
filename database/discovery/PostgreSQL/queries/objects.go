package queries

import (
	"blueprint/database/discovery/PostgreSQL/models"

	"gorm.io/gorm"
)

func Schemas(db *gorm.DB) ([]models.Schema, error) {
	var schemas []models.Schema
	err := db.Raw(`
		SELECT n.oid AS oid, n.nspname AS name
		FROM pg_namespace AS n
		WHERE n.nspname <> 'information_schema'
		  AND n.nspname !~ '^pg_'
		ORDER BY n.nspname
	`).Scan(&schemas).Error
	return schemas, err
}

func Sequences(db *gorm.DB) ([]models.Sequence, error) {
	var sequences []models.Sequence
	err := db.Raw(`
		SELECT c.oid AS oid, COALESCE(owner_table.oid, 0) AS owner_table_oid,
		       n.nspname AS schema_name,
		       c.relname AS name,
		       format_type(s.seqtypid, NULL) AS data_type,
		       s.seqstart::text AS start_value,
		       s.seqincrement::text AS increment_by,
		       s.seqmin::text AS min_value,
	       s.seqmax::text AS max_value,
	       s.seqcache::text AS cache_size,
	       s.seqcycle AS cycles,
	       COALESCE(owner_ns.nspname, '') AS owner_schema,
	       COALESCE(owner_table.relname, '') AS owner_table,
	       COALESCE(owner_column.attname, '') AS owner_column,
	       COALESCE(dep.deptype = 'i', false) AS is_identity
		FROM pg_class AS c
		JOIN pg_namespace AS n ON n.oid = c.relnamespace
		JOIN pg_sequence AS s ON s.seqrelid = c.oid
		LEFT JOIN pg_depend AS dep
		  ON dep.classid = 'pg_class'::regclass
		 AND dep.objid = c.oid
		 AND dep.refclassid = 'pg_class'::regclass
		 AND dep.refobjsubid > 0
		 AND dep.deptype IN ('a', 'i')
		LEFT JOIN pg_class AS owner_table ON owner_table.oid = dep.refobjid
		LEFT JOIN pg_namespace AS owner_ns ON owner_ns.oid = owner_table.relnamespace
		LEFT JOIN pg_attribute AS owner_column
		  ON owner_column.attrelid = dep.refobjid
		 AND owner_column.attnum = dep.refobjsubid
		WHERE c.relkind = 'S'
		  AND n.nspname <> 'information_schema'
		  AND n.nspname !~ '^pg_'
		ORDER BY n.nspname, c.relname
	`).Scan(&sequences).Error
	return sequences, err
}

func ColumnGenerations(db *gorm.DB) ([]models.ColumnGeneration, error) {
	var columns []models.ColumnGeneration
	err := db.Raw(`
		SELECT n.nspname AS schema_name,
		       tbl.relname AS table_name,
		       a.attname AS column_name,
		       a.attidentity <> '' AS is_identity,
		       CASE a.attidentity WHEN 'a' THEN 'ALWAYS' WHEN 'd' THEN 'BY DEFAULT' ELSE '' END AS identity_mode,
		       COALESCE(pg_get_expr(ad.adbin, ad.adrelid), '') AS default_expression,
	       COALESCE(seq_ns.nspname, '') AS sequence_schema,
	       COALESCE(seq.relname, '') AS sequence_name
		FROM pg_class AS tbl
		JOIN pg_namespace AS n ON n.oid = tbl.relnamespace
		JOIN pg_attribute AS a ON a.attrelid = tbl.oid
		LEFT JOIN pg_attrdef AS ad ON ad.adrelid = tbl.oid AND ad.adnum = a.attnum
		LEFT JOIN pg_depend AS dep
		  ON dep.classid = 'pg_attrdef'::regclass
		 AND dep.objid = ad.oid
		 AND dep.refclassid = 'pg_class'::regclass
		 AND dep.refobjsubid = 0
		 AND dep.deptype = 'n'
		LEFT JOIN pg_class AS seq ON seq.oid = dep.refobjid AND seq.relkind = 'S'
		LEFT JOIN pg_namespace AS seq_ns ON seq_ns.oid = seq.relnamespace
		WHERE tbl.relkind IN ('r', 'p')
		  AND a.attnum > 0
		  AND NOT a.attisdropped
		  AND (a.attidentity <> '' OR ad.oid IS NOT NULL)
		  AND n.nspname <> 'information_schema'
		  AND n.nspname !~ '^pg_'
		ORDER BY n.nspname, tbl.relname, a.attnum
	`).Scan(&columns).Error
	return columns, err
}
