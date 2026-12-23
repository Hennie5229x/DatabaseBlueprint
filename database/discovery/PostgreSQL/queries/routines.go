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
		       pg_get_functiondef(p.oid) AS definition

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
