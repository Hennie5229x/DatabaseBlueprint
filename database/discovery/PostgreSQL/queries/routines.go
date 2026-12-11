package queries

import (
	"blueprint/database/discovery/PostgreSQL/models"

	"gorm.io/gorm"
)

func Routines(db *gorm.DB) ([]models.Routine, error) {
	var routines []models.Routine
	err := db.Raw(`
		SELECT p.oid AS oid,
		       n.nspname AS schema_name,
		       p.proname AS name,
		       pg_get_function_identity_arguments(p.oid) AS identity_arguments,
		       p.prokind::text AS kind,
		       pg_get_functiondef(p.oid) AS definition,
		       EXISTS (
		           SELECT 1
		           FROM pg_depend AS dep
		           JOIN pg_class AS relation ON relation.oid = dep.refobjid
		           JOIN pg_namespace AS relation_ns ON relation_ns.oid = relation.relnamespace
		           WHERE dep.classid = 'pg_proc'::regclass
		             AND dep.objid = p.oid
		             AND dep.refclassid = 'pg_class'::regclass
		             AND relation.relkind IN ('r', 'p', 'f')
		             AND relation_ns.nspname <> 'information_schema'
		             AND relation_ns.nspname !~ '^pg_'
		       ) AS has_table_dependencies,
		       EXISTS (
		           SELECT 1
		           FROM pg_depend AS dep
		           JOIN pg_class AS relation ON relation.oid = dep.refobjid
		           JOIN pg_namespace AS relation_ns ON relation_ns.oid = relation.relnamespace
		           WHERE dep.classid = 'pg_proc'::regclass
		             AND dep.objid = p.oid
		             AND dep.refclassid = 'pg_class'::regclass
		             AND relation.relkind IN ('v', 'm')
		             AND relation_ns.nspname <> 'information_schema'
		             AND relation_ns.nspname !~ '^pg_'
		       ) AS has_view_dependencies,
		       p.prorettype = 'trigger'::regtype AS is_trigger_function
		FROM pg_proc AS p
		JOIN pg_namespace AS n ON n.oid = p.pronamespace
		WHERE p.prokind IN ('f', 'p')
		  AND n.nspname <> 'information_schema'
		  AND n.nspname !~ '^pg_'
		  AND NOT EXISTS (
		      SELECT 1 FROM pg_depend AS extension_member
		      WHERE extension_member.classid = 'pg_proc'::regclass
		        AND extension_member.objid = p.oid
		        AND extension_member.refclassid = 'pg_extension'::regclass
		        AND extension_member.deptype = 'e'
		  )
		ORDER BY n.nspname, p.proname, pg_get_function_identity_arguments(p.oid)
	`).Scan(&routines).Error
	return routines, err
}

func RoutineDependencies(db *gorm.DB) ([]models.RoutineDependency, error) {
	var dependencies []models.RoutineDependency
	err := db.Raw(`
		SELECT dep.objid AS routine_oid,
		       dep.refobjid AS depends_on_oid
		FROM pg_depend AS dep
		JOIN pg_proc AS routine ON routine.oid = dep.objid
		JOIN pg_proc AS referenced ON referenced.oid = dep.refobjid
		JOIN pg_namespace AS routine_ns ON routine_ns.oid = routine.pronamespace
		WHERE dep.classid = 'pg_proc'::regclass
		  AND dep.refclassid = 'pg_proc'::regclass
		  AND dep.deptype = 'n'
		  AND routine.prokind IN ('f', 'p')
		  AND referenced.prokind IN ('f', 'p')
		  AND routine_ns.nspname <> 'information_schema'
		  AND routine_ns.nspname !~ '^pg_'
		ORDER BY dep.objid, dep.refobjid
	`).Scan(&dependencies).Error
	return dependencies, err
}
