package queries

import (
	"blueprint/database/discovery/PostgreSQL/models"

	"gorm.io/gorm"
)

func Tables(db *gorm.DB) ([]models.Table, error) {
	var tables []models.Table
	err := db.Raw(`
		SELECT tbl.oid AS oid,
		       n.nspname AS schema_name,
		       tbl.relname AS name,
		       COALESCE(obj_description(tbl.oid, 'pg_class'), '') AS comment,
		       obj_description(tbl.oid, 'pg_class') IS NOT NULL AS has_comment,
		       CASE WHEN tbl.relkind = 'p' THEN pg_get_partkeydef(tbl.oid) ELSE '' END AS partition_key
		FROM pg_class AS tbl
		JOIN pg_namespace AS n ON n.oid = tbl.relnamespace
		WHERE tbl.relkind IN ('r', 'p')
		  AND NOT tbl.relispartition
		  AND n.nspname <> 'information_schema'
		  AND n.nspname !~ '^pg_'
		  AND (tbl.relkind = 'p' OR NOT EXISTS (SELECT 1 FROM pg_inherits AS i WHERE i.inhrelid = tbl.oid OR i.inhparent = tbl.oid))
		ORDER BY n.nspname, tbl.relname
	`).Scan(&tables).Error
	return tables, err
}

func TableColumns(db *gorm.DB) ([]models.Column, error) {
	var columns []models.Column
	err := db.Raw(`
		SELECT tbl.oid AS table_oid, COALESCE(ad.oid, 0) AS default_oid,
		       COALESCE(parent_ad.oid, 0) AS parent_default_oid,
		       COALESCE(pg_get_expr(parent_ad.adbin, parent_ad.adrelid), '') AS parent_default_expression,
		       n.nspname AS schema_name,
		       tbl.relname AS table_name,
		       a.attnum AS ordinal,
		       a.attname AS name,
		       format_type(a.atttypid, a.atttypmod) AS data_type,
		       NOT a.attnotnull AS nullable,
		       COALESCE(pg_get_expr(ad.adbin, ad.adrelid), '') AS default_expression,
		       CASE a.attidentity WHEN 'a' THEN 'ALWAYS' WHEN 'd' THEN 'BY DEFAULT' ELSE '' END AS identity_mode,
		       COALESCE(identity_ns.nspname, '') AS identity_sequence_schema,
		       COALESCE(identity_seq.relname, '') AS identity_sequence_name,
	       COALESCE(seqopt.seqstart::text, '') AS identity_start,
	       COALESCE(seqopt.seqincrement::text, '') AS identity_increment,
	       COALESCE(seqopt.seqmin::text, '') AS identity_min,
	       COALESCE(seqopt.seqmax::text, '') AS identity_max,
	       COALESCE(seqopt.seqcache::text, '') AS identity_cache,
	       COALESCE(seqopt.seqcycle, false) AS identity_cycles,
	       a.attgenerated::text AS generated_mode,
	       CASE WHEN a.attgenerated <> '' THEN COALESCE(pg_get_expr(ad.adbin, ad.adrelid), '') ELSE '' END AS generated_expr,
	       CASE WHEN a.attcollation <> 0 AND a.attcollation <> attr_type.typcollation
	            THEN quote_ident(coll_ns.nspname) || '.' || quote_ident(coll.collname)
	            ELSE '' END AS collation,
	       COALESCE(col_description(tbl.oid, a.attnum), '') AS comment,
	       col_description(tbl.oid, a.attnum) IS NOT NULL AS has_comment
		FROM pg_class AS tbl
		JOIN pg_namespace AS n ON n.oid = tbl.relnamespace
		JOIN pg_attribute AS a ON a.attrelid = tbl.oid
		JOIN pg_type AS attr_type ON attr_type.oid = a.atttypid
		LEFT JOIN pg_attrdef AS ad ON ad.adrelid = tbl.oid AND ad.adnum = a.attnum
		LEFT JOIN pg_inherits AS parent_inh ON tbl.relispartition AND parent_inh.inhrelid = tbl.oid
		LEFT JOIN pg_attribute AS parent_att ON parent_att.attrelid = parent_inh.inhparent
		  AND parent_att.attname = a.attname AND NOT parent_att.attisdropped
		LEFT JOIN pg_attrdef AS parent_ad ON parent_ad.adrelid = parent_att.attrelid AND parent_ad.adnum = parent_att.attnum
		LEFT JOIN pg_collation AS coll ON coll.oid = a.attcollation
		LEFT JOIN pg_namespace AS coll_ns ON coll_ns.oid = coll.collnamespace
		LEFT JOIN pg_depend AS seqdep
		  ON seqdep.classid = 'pg_class'::regclass
		 AND seqdep.refclassid = 'pg_class'::regclass
		 AND seqdep.refobjid = tbl.oid
		 AND seqdep.refobjsubid = a.attnum
		 AND seqdep.deptype = 'i'
		LEFT JOIN pg_sequence AS seqopt ON seqopt.seqrelid = seqdep.objid
		LEFT JOIN pg_class AS identity_seq ON identity_seq.oid = seqopt.seqrelid
		LEFT JOIN pg_namespace AS identity_ns ON identity_ns.oid = identity_seq.relnamespace
		WHERE tbl.relkind IN ('r', 'p')
		  AND a.attnum > 0
		  AND NOT a.attisdropped
		  AND n.nspname <> 'information_schema'
		  AND n.nspname !~ '^pg_'
		  AND (tbl.relkind = 'p' OR tbl.relispartition OR NOT EXISTS (SELECT 1 FROM pg_inherits AS i WHERE i.inhrelid = tbl.oid OR i.inhparent = tbl.oid))
		ORDER BY n.nspname, tbl.relname, a.attnum
	`).Scan(&columns).Error
	return columns, err
}

func TableConstraints(db *gorm.DB) ([]models.TableConstraint, error) {
	var constraints []models.TableConstraint
	err := db.Raw(`
		SELECT con.oid AS oid, tbl.oid AS table_oid,
		       n.nspname AS schema_name,
		       tbl.relname AS table_name,
		       con.conname AS name,
		       con.contype::text AS kind,
		       pg_get_constraintdef(con.oid, false) AS definition
		FROM pg_constraint AS con
		JOIN pg_class AS tbl ON tbl.oid = con.conrelid
		JOIN pg_namespace AS n ON n.oid = tbl.relnamespace
		WHERE con.contype IN ('p', 'u', 'c', 'f', 'x') AND con.conparentid = 0
		  AND tbl.relkind IN ('r', 'p')
		  AND n.nspname <> 'information_schema'
		  AND n.nspname !~ '^pg_'
		  AND (NOT tbl.relispartition OR (con.conislocal AND con.coninhcount = 0))
		  AND (tbl.relkind = 'p' OR tbl.relispartition OR NOT EXISTS (SELECT 1 FROM pg_inherits AS i WHERE i.inhrelid = tbl.oid OR i.inhparent = tbl.oid))
		ORDER BY n.nspname, tbl.relname, con.contype, con.conname
	`).Scan(&constraints).Error
	return constraints, err
}

func Indexes(db *gorm.DB) ([]models.Index, error) {
	var indexes []models.Index
	err := db.Raw(`
		SELECT index_rel.oid AS oid,
	       index_ns.nspname AS schema_name,
	       tbl.relname AS table_name,
	       index_rel.relname AS name,
	       -- Recreate attached indexes recursively instead of leaving an invalid parent.
	       CASE WHEN index_rel.relkind = 'I' THEN
	           replace(pg_get_indexdef(index_rel.oid, 0, false),
	                   format(' ON ONLY %s USING ', tbl.oid::regclass),
	                   format(' ON %s USING ', tbl.oid::regclass))
	           ELSE pg_get_indexdef(index_rel.oid, 0, false) END AS definition,
	       am.amname AS access_method,
	       idx.indisunique AS is_unique,
	       idx.indpred IS NOT NULL AS is_partial,
	       idx.indexprs IS NOT NULL AS has_expressions,
	       GREATEST(idx.indnatts - idx.indnkeyatts, 0)::int AS included_columns,
	       COALESCE(array_to_string(index_rel.reloptions, ','), '') AS storage_options,
	       COALESCE(ts.spcname, '') AS tablespace
		FROM pg_index AS idx
		JOIN pg_class AS index_rel ON index_rel.oid = idx.indexrelid
		JOIN pg_namespace AS index_ns ON index_ns.oid = index_rel.relnamespace
		JOIN pg_class AS tbl ON tbl.oid = idx.indrelid
		JOIN pg_namespace AS table_ns ON table_ns.oid = tbl.relnamespace
		JOIN pg_am AS am ON am.oid = index_rel.relam
		LEFT JOIN pg_tablespace AS ts ON ts.oid = index_rel.reltablespace
		LEFT JOIN pg_constraint AS constraint_index
		  ON constraint_index.conindid = index_rel.oid
		 AND constraint_index.contype IN ('p', 'u', 'x')
		WHERE tbl.relkind IN ('r', 'm', 'p')
		  AND index_rel.relkind IN ('i', 'I')
		  AND idx.indisvalid
		  AND idx.indisready
		  AND idx.indislive
		  AND constraint_index.oid IS NULL
		  AND table_ns.nspname <> 'information_schema'
		  AND table_ns.nspname !~ '^pg_'
		  AND NOT EXISTS (SELECT 1 FROM pg_inherits AS i WHERE i.inhrelid = index_rel.oid)
		  AND (tbl.relkind = 'p' OR tbl.relispartition OR NOT EXISTS (SELECT 1 FROM pg_inherits AS i WHERE i.inhrelid = tbl.oid OR i.inhparent = tbl.oid))
		ORDER BY table_ns.nspname, tbl.relname, index_rel.relname
	`).Scan(&indexes).Error
	return indexes, err
}
