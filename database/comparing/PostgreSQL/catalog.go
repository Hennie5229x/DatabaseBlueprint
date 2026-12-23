package postgresql

import (
	"database/sql"
	"fmt"

	"gorm.io/gorm"
)

type TableName struct {
	Schema string
	Name   string
}

type Column struct {
	Name             string
	DataType         string
	Collation        string
	Nullable         bool
	Default          string
	Identity         string
	Generated        string
	Storage          string
	DefaultStorage   string
	Compression      string
	StatisticsTarget int
	Options          string
	Comment          string
	HasComment       bool
	DropDependencies string `gorm:"column:drop_dependencies"`
}

type Table struct {
	Simple  bool
	Columns []Column
}

type ObjectKey struct {
	Kind   string
	Schema string
	Parent string
	Name   string
}

type Snapshot struct {
	Database string
	Tables   map[TableName]*Table
	Objects  map[ObjectKey]string
}

// ReadSnapshot uses a read-only transaction and a fixed search path for stable
// PostgreSQL deparsing. OIDs and sequence values are deliberately excluded.
func ReadSnapshot(db *gorm.DB) (Snapshot, error) {
	snapshot := Snapshot{Tables: make(map[TableName]*Table), Objects: make(map[ObjectKey]string)}
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SET LOCAL search_path TO pg_catalog").Error; err != nil {
			return err
		}
		if err := tx.Raw("SELECT current_database()").Scan(&snapshot.Database).Error; err != nil {
			return fmt.Errorf("read database name: %w", err)
		}
		var tables []struct {
			Schema string
			Name   string
			Simple bool
		}
		if err := tx.Raw(`
			SELECT n.nspname AS schema, c.relname AS name,
			       c.relkind = 'r' AND NOT c.relispartition
			       AND NOT EXISTS (SELECT 1 FROM pg_inherits i WHERE i.inhrelid = c.oid OR i.inhparent = c.oid) AS simple
			FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
			WHERE c.relkind IN ('r','p','f','v','m')
			  AND n.nspname <> 'information_schema' AND n.nspname !~ '^pg_'
			ORDER BY n.nspname, c.relname
		`).Scan(&tables).Error; err != nil {
			return fmt.Errorf("read relations: %w", err)
		}
		for _, table := range tables {
			snapshot.Tables[TableName{table.Schema, table.Name}] = &Table{Simple: table.Simple}
		}
		type catalogColumn struct {
			Schema string
			Table  string
			Column
		}
		var columns []catalogColumn
		if err := tx.Raw(`
			SELECT n.nspname AS schema, c.relname AS "table", a.attname AS name,
			       format_type(a.atttypid, a.atttypmod) AS data_type,
			       CASE WHEN a.attcollation <> 0 AND a.attcollation <> t.typcollation
			            THEN format('%I.%I', cn.nspname, co.collname) ELSE '' END AS collation,
			       NOT a.attnotnull AS nullable,
			       COALESCE(pg_get_expr(d.adbin, d.adrelid), '') AS "default",
			       a.attidentity::text AS identity, a.attgenerated::text AS generated,
			       a.attstorage::text AS storage, t.typstorage::text AS default_storage,
			       a.attcompression::text AS compression, COALESCE(a.attstattarget, -1) AS statistics_target,
			       COALESCE(array_to_string(a.attoptions, ','), '') AS options,
			       COALESCE(col_description(c.oid, a.attnum), '') AS comment,
			       col_description(c.oid, a.attnum) IS NOT NULL AS has_comment,
			       COALESCE((
			         SELECT string_agg(pg_describe_object(dep.classid, dep.objid, dep.objsubid), ', '
			                           ORDER BY pg_describe_object(dep.classid, dep.objid, dep.objsubid))
			         FROM pg_depend dep
			         WHERE dep.refclassid = 'pg_class'::regclass AND dep.refobjid = c.oid AND dep.refobjsubid = a.attnum
			           AND NOT (dep.classid = 'pg_attrdef'::regclass AND dep.objid = COALESCE(d.oid, 0))
			           AND NOT (dep.classid = 'pg_constraint'::regclass AND EXISTS (
			             SELECT 1 FROM pg_constraint con WHERE con.oid = dep.objid
			               AND con.contype = 'n' AND con.conrelid = c.oid AND con.conkey = ARRAY[a.attnum]::smallint[]))
			       ), '') AS drop_dependencies
			FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
			JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
			JOIN pg_type t ON t.oid = a.atttypid
			LEFT JOIN pg_attrdef d ON d.adrelid = c.oid AND d.adnum = a.attnum
			LEFT JOIN pg_collation co ON co.oid = a.attcollation
			LEFT JOIN pg_namespace cn ON cn.oid = co.collnamespace
			WHERE c.relkind IN ('r','p','f','v','m') AND n.nspname <> 'information_schema' AND n.nspname !~ '^pg_'
			ORDER BY n.nspname, c.relname, a.attnum
		`).Scan(&columns).Error; err != nil {
			return fmt.Errorf("read columns: %w", err)
		}
		for _, column := range columns {
			table := snapshot.Tables[TableName{column.Schema, column.Table}]
			if table == nil {
				return fmt.Errorf("column belongs to unknown relation %s.%s", column.Schema, column.Table)
			}
			table.Columns = append(table.Columns, column.Column)
		}
		var objects []struct {
			Kind       string
			Schema     string
			Parent     string
			Name       string
			Definition string
		}
		if err := tx.Raw(catalogObjectsSQL).Scan(&objects).Error; err != nil {
			return fmt.Errorf("read schema objects: %w", err)
		}
		for _, object := range objects {
			snapshot.Objects[ObjectKey{object.Kind, object.Schema, object.Parent, object.Name}] = object.Definition
		}
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	return snapshot, err
}

// Definitions are compared as catalog signatures. Objects outside the column
// MVP are reported for review whenever their signatures differ.
const catalogObjectsSQL = `
SELECT 'schema' AS kind, n.nspname AS schema, '' AS parent, '' AS name, '' AS definition
FROM pg_namespace n WHERE n.nspname <> 'information_schema' AND n.nspname !~ '^pg_'
UNION ALL
SELECT 'relation', n.nspname, '', c.relname,
       jsonb_build_array(c.relkind, c.relpersistence, c.relispartition,
         c.relrowsecurity, c.relforcerowsecurity, c.relreplident,
         COALESCE(am.amname, ''), COALESCE(ts.spcname, ''),
         ARRAY(SELECT unnest(c.reloptions) ORDER BY 1),
         COALESCE(pg_get_partkeydef(c.oid), ''), COALESCE(pg_get_expr(c.relpartbound, c.oid), ''),
         ARRAY(SELECT format('%I.%I', pn.nspname, p.relname)
               FROM pg_inherits i JOIN pg_class p ON p.oid = i.inhparent
               JOIN pg_namespace pn ON pn.oid = p.relnamespace
               WHERE i.inhrelid = c.oid ORDER BY i.inhseqno),
         CASE WHEN c.relkind IN ('v','m') THEN pg_get_viewdef(c.oid, false) ELSE '' END,
         COALESCE(obj_description(c.oid, 'pg_class'), ''))::text
FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
LEFT JOIN pg_am am ON am.oid = c.relam LEFT JOIN pg_tablespace ts ON ts.oid = c.reltablespace
WHERE c.relkind IN ('r','p','f','v','m') AND n.nspname <> 'information_schema' AND n.nspname !~ '^pg_'
UNION ALL
SELECT 'constraint', n.nspname, c.relname, con.conname,
       jsonb_build_array(con.contype, pg_get_constraintdef(con.oid, false), con.convalidated)::text
FROM pg_constraint con JOIN pg_class c ON c.oid = con.conrelid
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname <> 'information_schema' AND n.nspname !~ '^pg_' AND con.contype <> 'n'
UNION ALL
SELECT 'index', n.nspname, t.relname, i.relname,
       jsonb_build_array(pg_get_indexdef(i.oid), x.indisvalid, x.indisready, x.indislive)::text
FROM pg_index x JOIN pg_class i ON i.oid = x.indexrelid
JOIN pg_class t ON t.oid = x.indrelid JOIN pg_namespace n ON n.oid = t.relnamespace
WHERE n.nspname <> 'information_schema' AND n.nspname !~ '^pg_'
UNION ALL
SELECT 'trigger', n.nspname, c.relname, t.tgname,
       jsonb_build_array(pg_get_triggerdef(t.oid, false), t.tgenabled)::text
FROM pg_trigger t JOIN pg_class c ON c.oid = t.tgrelid JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE NOT t.tgisinternal AND n.nspname <> 'information_schema' AND n.nspname !~ '^pg_'
UNION ALL
SELECT 'rule', n.nspname, c.relname, r.rulename, pg_get_ruledef(r.oid, false)
FROM pg_rewrite r JOIN pg_class c ON c.oid = r.ev_class JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE r.rulename <> '_RETURN' AND n.nspname <> 'information_schema' AND n.nspname !~ '^pg_'
UNION ALL
SELECT 'policy', n.nspname, c.relname, p.polname,
       jsonb_build_array(p.polcmd, p.polpermissive,
         ARRAY(SELECT CASE WHEN role = 0 THEN 'PUBLIC' ELSE pg_get_userbyid(role) END FROM unnest(p.polroles) role ORDER BY 1),
         pg_get_expr(p.polqual, p.polrelid), pg_get_expr(p.polwithcheck, p.polrelid))::text
FROM pg_policy p JOIN pg_class c ON c.oid = p.polrelid JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname <> 'information_schema' AND n.nspname !~ '^pg_'
UNION ALL
SELECT 'routine', n.nspname, p.proname, pg_get_function_identity_arguments(p.oid), pg_get_functiondef(p.oid)
FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
WHERE p.prokind IN ('f','p','w') AND n.nspname <> 'information_schema' AND n.nspname !~ '^pg_'
UNION ALL
SELECT 'sequence', n.nspname, '', c.relname,
       jsonb_build_array(format_type(s.seqtypid, NULL), s.seqstart, s.seqincrement, s.seqmin, s.seqmax, s.seqcache, s.seqcycle,
         COALESCE((SELECT format('%I.%I.%I', pn.nspname, p.relname, a.attname)
                   FROM pg_depend d JOIN pg_class p ON p.oid = d.refobjid
                   JOIN pg_namespace pn ON pn.oid = p.relnamespace
                   JOIN pg_attribute a ON a.attrelid = p.oid AND a.attnum = d.refobjsubid
                   WHERE d.classid = 'pg_class'::regclass AND d.objid = c.oid
                     AND d.refclassid = 'pg_class'::regclass AND d.deptype IN ('a','i') AND d.refobjsubid > 0 LIMIT 1), ''))::text
FROM pg_sequence s JOIN pg_class c ON c.oid = s.seqrelid JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname <> 'information_schema' AND n.nspname !~ '^pg_'
UNION ALL
SELECT 'type', n.nspname, '', t.typname,
       jsonb_build_array(t.typtype, CASE WHEN t.typtype = 'd' THEN format_type(t.typbasetype, t.typtypmod) ELSE '' END,
         t.typnotnull, COALESCE(t.typdefault, ''),
         ARRAY(SELECT e.enumlabel FROM pg_enum e WHERE e.enumtypid = t.oid ORDER BY e.enumsortorder),
         ARRAY(SELECT pg_get_constraintdef(con.oid, false) FROM pg_constraint con WHERE con.contypid = t.oid ORDER BY con.conname),
         COALESCE((SELECT jsonb_agg(jsonb_build_array(a.attname, format_type(a.atttypid, a.atttypmod), a.attcollation::regcollation::text) ORDER BY a.attnum)
                   FROM pg_attribute a WHERE a.attrelid = t.typrelid AND a.attnum > 0 AND NOT a.attisdropped), '[]'::jsonb),
         COALESCE((SELECT jsonb_build_array(format_type(r.rngsubtype, NULL), r.rngcanonical::regprocedure::text,
                   r.rngsubdiff::regprocedure::text)::text FROM pg_range r WHERE r.rngtypid = t.oid), ''))::text
FROM pg_type t JOIN pg_namespace n ON n.oid = t.typnamespace
LEFT JOIN pg_class c ON c.oid = t.typrelid
WHERE t.typtype IN ('b','d','e','c','r','m') AND t.typelem = 0
  AND (t.typrelid = 0 OR c.relkind = 'c')
  AND n.nspname <> 'information_schema' AND n.nspname !~ '^pg_'
UNION ALL
SELECT 'extension', n.nspname, '', e.extname, e.extversion
FROM pg_extension e JOIN pg_namespace n ON n.oid = e.extnamespace
`
