package queries

import (
	"blueprint/database/discovery/PostgreSQL/models"

	"gorm.io/gorm"
)

func Types(db *gorm.DB) ([]models.Type, error) {
	var types []models.Type
	err := db.Raw(`
		SELECT t.oid AS oid,
		       n.nspname AS schema_name,
		       t.typname AS name,
		       t.typtype::text AS kind,
		       CASE WHEN t.typtype = 'd' THEN
		           CASE WHEN base_ns.nspname = 'pg_catalog'
		                THEN format_type(base.oid, t.typtypmod)
		                ELSE quote_ident(base_ns.nspname) || '.' || quote_ident(base.typname) ||
		                     CASE WHEN t.typtypmod >= 0 THEN substring(format_type(base.oid, t.typtypmod) FROM '\(.*\)$') ELSE '' END
		           END
		           ELSE '' END AS base_type,
		       CASE WHEN t.typtype = 'd' THEN t.typbasetype ELSE 0 END AS base_type_oid,
		       t.typnotnull AS not_null,
		       COALESCE(t.typdefault, '') AS default_expression,
		       COALESCE((
		           SELECT string_agg(format('CONSTRAINT %I %s', c.conname, pg_get_constraintdef(c.oid)), E'\n    ' ORDER BY c.conname)
		           FROM pg_constraint AS c
		           WHERE c.contypid = t.oid AND c.contype = 'c'
		       ), '') AS domain_checks,
		       CASE WHEN t.typtype = 'r' THEN
		           CASE WHEN subtype_ns.nspname = 'pg_catalog'
		                THEN format_type(subtype.oid, -1)
		                ELSE quote_ident(subtype_ns.nspname) || '.' || quote_ident(subtype.typname)
		           END
		           ELSE '' END AS range_subtype,
		       CASE WHEN t.typtype = 'r' THEN range.rngsubtype ELSE 0 END AS range_subtype_oid,
		       CASE WHEN t.typtype = 'r' THEN quote_ident(opclass_ns.nspname) || '.' || quote_ident(opclass.opcname) ELSE '' END AS subtype_opclass,
		       CASE WHEN t.typtype = 'r' AND range.rngcollation <> 0 THEN quote_ident(coll_ns.nspname) || '.' || quote_ident(coll.collname) ELSE '' END AS range_collation,
		       CASE WHEN canonical.oid IS NOT NULL THEN quote_ident(canonical_ns.nspname) || '.' || quote_ident(canonical.proname) ELSE '' END AS canonical_function,
		       CASE WHEN subdiff.oid IS NOT NULL THEN quote_ident(subdiff_ns.nspname) || '.' || quote_ident(subdiff.proname) ELSE '' END AS subtype_diff_function,
		       COALESCE(multirange.typname, '') AS multirange_name
		FROM pg_type AS t
		JOIN pg_namespace AS n ON n.oid = t.typnamespace
		LEFT JOIN pg_type AS base ON base.oid = t.typbasetype
		LEFT JOIN pg_namespace AS base_ns ON base_ns.oid = base.typnamespace
		LEFT JOIN pg_range AS range ON range.rngtypid = t.oid
		LEFT JOIN pg_type AS subtype ON subtype.oid = range.rngsubtype
		LEFT JOIN pg_namespace AS subtype_ns ON subtype_ns.oid = subtype.typnamespace
		LEFT JOIN pg_opclass AS opclass ON opclass.oid = range.rngsubopc
		LEFT JOIN pg_namespace AS opclass_ns ON opclass_ns.oid = opclass.opcnamespace
		LEFT JOIN pg_collation AS coll ON coll.oid = range.rngcollation
		LEFT JOIN pg_namespace AS coll_ns ON coll_ns.oid = coll.collnamespace
		LEFT JOIN pg_proc AS canonical ON canonical.oid = range.rngcanonical
		LEFT JOIN pg_namespace AS canonical_ns ON canonical_ns.oid = canonical.pronamespace
		LEFT JOIN pg_proc AS subdiff ON subdiff.oid = range.rngsubdiff
		LEFT JOIN pg_namespace AS subdiff_ns ON subdiff_ns.oid = subdiff.pronamespace
		LEFT JOIN pg_type AS multirange ON multirange.oid = NULLIF(to_jsonb(range)->>'rngmultitypid', '')::oid
		LEFT JOIN pg_class AS type_relation ON type_relation.oid = t.typrelid
		WHERE t.typtype IN ('d', 'e', 'c', 'r')
		  AND (t.typtype <> 'c' OR type_relation.relkind = 'c')
		  AND n.nspname <> 'information_schema'
		  AND n.nspname !~ '^pg_'
		ORDER BY n.nspname, t.typname
	`).Scan(&types).Error
	return types, err
}

func EnumLabels(db *gorm.DB, typeOID uint32) ([]string, error) {
	var labels []string
	err := db.Raw(`SELECT enumlabel FROM pg_enum WHERE enumtypid = ? ORDER BY enumsortorder`, typeOID).Scan(&labels).Error
	return labels, err
}

func CompositeAttributes(db *gorm.DB, typeOID uint32) ([]models.CompositeAttribute, error) {
	var attributes []models.CompositeAttribute
	err := db.Raw(`
		SELECT a.attname AS name,
		       CASE WHEN type_ns.nspname = 'pg_catalog'
		            THEN format_type(attr_type.oid, a.atttypmod)
		            ELSE quote_ident(type_ns.nspname) || '.' || quote_ident(attr_type.typname) ||
		                 CASE WHEN a.atttypmod >= 0 THEN substring(format_type(attr_type.oid, a.atttypmod) FROM '\(.*\)$') ELSE '' END
		       END AS data_type,
	       CASE WHEN a.attcollation <> 0 AND a.attcollation <> attr_type.typcollation
	            THEN quote_ident(coll_ns.nspname) || '.' || quote_ident(coll.collname)
	            ELSE '' END AS collation,
		       a.atttypid AS type_oid
		FROM pg_type AS t
		JOIN pg_class AS rel ON rel.oid = t.typrelid
		JOIN pg_attribute AS a ON a.attrelid = rel.oid
		JOIN pg_type AS attr_type ON attr_type.oid = a.atttypid
		JOIN pg_namespace AS type_ns ON type_ns.oid = attr_type.typnamespace
		LEFT JOIN pg_collation AS coll ON coll.oid = a.attcollation
		LEFT JOIN pg_namespace AS coll_ns ON coll_ns.oid = coll.collnamespace
		WHERE t.oid = ? AND a.attnum > 0 AND NOT a.attisdropped
		ORDER BY a.attnum
	`, typeOID).Scan(&attributes).Error
	return attributes, err
}

func TypeDependencies(db *gorm.DB) ([]models.TypeDependency, error) {
	var dependencies []models.TypeDependency
	err := db.Raw(`
		SELECT t.oid AS type_oid, t.typbasetype AS depends_on_oid
		FROM pg_type AS t
		WHERE t.typtype = 'd' AND t.typbasetype <> 0
		UNION
		SELECT t.oid AS type_oid, a.atttypid AS depends_on_oid
		FROM pg_type AS t
		JOIN pg_attribute AS a ON a.attrelid = t.typrelid
		WHERE t.typtype = 'c' AND a.attnum > 0 AND NOT a.attisdropped
		UNION
		SELECT t.oid AS type_oid, r.rngsubtype AS depends_on_oid
		FROM pg_type AS t
		JOIN pg_range AS r ON r.rngtypid = t.oid
		ORDER BY type_oid, depends_on_oid
	`).Scan(&dependencies).Error
	return dependencies, err
}
