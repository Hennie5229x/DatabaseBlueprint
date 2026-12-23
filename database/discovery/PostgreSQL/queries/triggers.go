package queries

import (
	"blueprint/database/discovery/PostgreSQL/models"

	"gorm.io/gorm"
)

func Triggers(db *gorm.DB) ([]models.Trigger, error) {
	var triggers []models.Trigger
	err := db.Raw(`
		SELECT t.oid AS oid,
	       n.nspname AS schema_name,
	       relation.relname AS table_name,
	       relation.relkind::text AS table_kind,
	       t.tgname AS name,
	       pg_get_triggerdef(t.oid, false) AS definition,
	       t.tgenabled::text AS enabled
		FROM pg_trigger AS t
		JOIN pg_class AS relation ON relation.oid = t.tgrelid
		JOIN pg_namespace AS n ON n.oid = relation.relnamespace
		WHERE NOT t.tgisinternal AND COALESCE((to_jsonb(t)->>'tgparentid')::oid, 0) = 0
		  AND relation.relkind IN ('r', 'p', 'v')
		  AND n.nspname <> 'information_schema'
		  AND n.nspname !~ '^pg_'
		ORDER BY n.nspname, relation.relname, t.tgname
	`).Scan(&triggers).Error
	return triggers, err
}
