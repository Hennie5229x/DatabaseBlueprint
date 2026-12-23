package queries

import (
	"blueprint/database/discovery/PostgreSQL/models"

	"gorm.io/gorm"
)

func Views(db *gorm.DB) ([]models.View, error) {
	var views []models.View
	err := db.Raw(`
		SELECT rel.oid AS oid,
		       n.nspname AS schema_name,
	       rel.relname AS name,
	       rel.relkind::text AS kind,
	       pg_get_viewdef(rel.oid, false) AS definition,
	       COALESCE((
	           SELECT string_agg(quote_ident(a.attname), ', ' ORDER BY a.attnum)
	           FROM pg_attribute AS a
	           WHERE a.attrelid = rel.oid AND a.attnum > 0 AND NOT a.attisdropped
	       ), '') AS column_list,
	       COALESCE((
	           SELECT string_agg(format('%I = %L', option.option_name, option.option_value), ', ' ORDER BY option.option_name)
	           FROM pg_options_to_table(rel.reloptions) AS option
	       ), '') AS options,
	       COALESCE(am.amname, '') AS access_method,
	       COALESCE(array_to_string(rel.reloptions, ', '), '') AS storage_options,
	       COALESCE(ts.spcname, '') AS tablespace,
	       rel.relispopulated AS is_populated
		FROM pg_class AS rel
		JOIN pg_namespace AS n ON n.oid = rel.relnamespace
		LEFT JOIN pg_am AS am ON am.oid = rel.relam
		LEFT JOIN pg_tablespace AS ts ON ts.oid = rel.reltablespace
		WHERE rel.relkind IN ('v', 'm')
		  AND n.nspname <> 'information_schema'
		  AND n.nspname !~ '^pg_'
		ORDER BY n.nspname, rel.relkind, rel.relname
	`).Scan(&views).Error
	return views, err
}
