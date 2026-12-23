package queries

import (
	"blueprint/database/discovery/PostgreSQL/models"
	"gorm.io/gorm"
)

func Partitions(db *gorm.DB) ([]models.Partition, error) {
	var partitions []models.Partition
	err := db.Raw(`
		WITH RECURSIVE tree AS (
			SELECT i.inhrelid, i.inhparent, 1 AS depth FROM pg_inherits i
			UNION ALL
			SELECT i.inhrelid, i.inhparent, tree.depth + 1 FROM pg_inherits i JOIN tree ON i.inhparent = tree.inhrelid
		), ranked AS (SELECT *, row_number() OVER (PARTITION BY inhrelid ORDER BY depth DESC) AS rn FROM tree)
		SELECT child.oid, child_ns.nspname AS schema_name, child.relname AS name,
		       parent_ns.nspname AS parent_schema, parent.relname AS parent_name,
		       pg_get_expr(child.relpartbound, child.oid) AS bound,
		       CASE WHEN child.relkind = 'p' THEN pg_get_partkeydef(child.oid) ELSE '' END AS partition_key,
		       COALESCE(obj_description(child.oid, 'pg_class'), '') AS comment,
		       obj_description(child.oid, 'pg_class') IS NOT NULL AS has_comment,
	       ranked.depth
		FROM ranked JOIN pg_class child ON child.oid = ranked.inhrelid
		JOIN pg_class parent ON parent.oid = ranked.inhparent
		JOIN pg_namespace child_ns ON child_ns.oid = child.relnamespace
		JOIN pg_namespace parent_ns ON parent_ns.oid = parent.relnamespace
		WHERE ranked.rn = 1 AND child.relispartition AND child.relkind IN ('r', 'p')
		  AND child_ns.nspname <> 'information_schema' AND child_ns.nspname !~ '^pg_'
		ORDER BY ranked.depth, child_ns.nspname, child.relname
	`).Scan(&partitions).Error
	return partitions, err
}

func ForeignTables(db *gorm.DB) ([]models.ForeignTable, error) {
	var tables []models.ForeignTable
	err := db.Raw(`
		SELECT tbl.oid, n.nspname AS schema_name, tbl.relname AS name,
		       srv.srvname AS server_name,
		       COALESCE((SELECT string_agg('    ' || quote_ident(a.attname) || ' ' || format_type(a.atttypid, a.atttypmod), E',\n' ORDER BY a.attnum)
		                 FROM pg_attribute a WHERE a.attrelid = tbl.oid AND a.attnum > 0 AND NOT a.attisdropped), '') AS columns,
		       COALESCE((SELECT string_agg(quote_ident(opt.option_name) || ' ' || quote_literal(opt.option_value), ', ' ORDER BY opt.option_name)
		                 FROM pg_options_to_table(ft.ftoptions) opt
		                 WHERE lower(opt.option_name) !~ '(password|secret|token|credential|private.?key)'), '') AS options
		FROM pg_foreign_table ft JOIN pg_class tbl ON tbl.oid = ft.ftrelid
		JOIN pg_namespace n ON n.oid = tbl.relnamespace
		JOIN pg_foreign_server srv ON srv.oid = ft.ftserver
		WHERE n.nspname <> 'information_schema' AND n.nspname !~ '^pg_'
		ORDER BY n.nspname, tbl.relname
	`).Scan(&tables).Error
	return tables, err
}
