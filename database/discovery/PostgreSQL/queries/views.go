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

func ViewDependencies(db *gorm.DB) ([]models.ViewDependency, error) {
	var dependencies []models.ViewDependency
	err := db.Raw(`
		SELECT rewrite.ev_class AS view_oid,
		       dep.refobjid AS depends_on_oid
		FROM pg_rewrite AS rewrite
		JOIN pg_depend AS dep ON dep.classid = 'pg_rewrite'::regclass AND dep.objid = rewrite.oid
		JOIN pg_class AS source_view ON source_view.oid = rewrite.ev_class
		JOIN pg_class AS referenced ON referenced.oid = dep.refobjid
		JOIN pg_namespace AS source_ns ON source_ns.oid = source_view.relnamespace
		WHERE rewrite.rulename = '_RETURN'
		  AND dep.refclassid = 'pg_class'::regclass
		  AND source_view.relkind IN ('v', 'm')
		  AND referenced.relkind IN ('v', 'm')
		  AND source_ns.nspname <> 'information_schema'
		  AND source_ns.nspname !~ '^pg_'
		ORDER BY rewrite.ev_class, dep.refobjid
	`).Scan(&dependencies).Error
	return dependencies, err
}
