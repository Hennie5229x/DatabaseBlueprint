package postgresql

import (
	"blueprint/database/discovery/PostgreSQL/models"
	"fmt"
	"sort"
	"strings"

	"gorm.io/gorm"
)

const (
	preData  = "pre_data"
	postData = "post_data"
)

func address(class string, oid uint32) models.CatalogAddress {
	return models.CatalogAddress{Class: class, OID: oid}
}

func schemaStep(file, name, class string, oid uint32, phase string) models.RunOrderObject {
	return models.RunOrderObject{File: file, Name: name, Phase: phase, Address: address(class, oid)}
}

func dependentStep(file, name, phase string, requires ...models.CatalogAddress) models.RunOrderObject {
	return models.RunOrderObject{File: file, Name: name, Phase: phase, Requires: requires}
}

type catalogDependency struct {
	Class    string
	OID      uint32 `gorm:"column:oid"`
	RefClass string
	RefOID   uint32 `gorm:"column:ref_oid"`
	Kind     string
}

type catalogAlias struct {
	Class    string
	OID      uint32 `gorm:"column:oid"`
	RefClass string
	RefOID   uint32 `gorm:"column:ref_oid"`
}

// PostgreSQL records dependencies on implementation objects such as row types,
// rewrite rules and constraint indexes. Map those objects to the script that
// actually creates them before sorting the scripts.
func planPostgreSQLRunOrder(db *gorm.DB, steps models.RunOrder) (models.RunOrder, error) {
	var aliases []catalogAlias
	err := db.Raw(`
		SELECT 'pg_type' AS class, t.oid, 'pg_class' AS ref_class, t.typrelid AS ref_oid
		FROM pg_type t JOIN pg_class c ON c.oid = t.typrelid
		WHERE t.typrelid <> 0 AND c.relkind <> 'c'
		UNION ALL
		SELECT 'pg_type', a.oid, 'pg_type', t.oid
		FROM pg_type t JOIN pg_type a ON a.oid = t.typarray
		WHERE t.typarray <> 0
		UNION ALL
		SELECT 'pg_type', (to_jsonb(r)->>'rngmultitypid')::oid, 'pg_type', rngtypid
		FROM pg_range r WHERE COALESCE((to_jsonb(r)->>'rngmultitypid')::oid, 0) <> 0
		UNION ALL
		SELECT 'pg_class', c.oid, 'pg_type', c.reltype
		FROM pg_class c WHERE c.relkind = 'c' AND c.reltype <> 0
		UNION ALL
		SELECT 'pg_constraint', c.oid, 'pg_class', c.conrelid
		FROM pg_constraint c WHERE c.conrelid <> 0
		UNION ALL
		SELECT 'pg_constraint', c.oid, 'pg_type', c.contypid
		FROM pg_constraint c WHERE c.contypid <> 0
		UNION ALL
		SELECT 'pg_attrdef', a.oid, 'pg_class', a.adrelid FROM pg_attrdef a
		UNION ALL
		SELECT 'pg_rewrite', r.oid, 'pg_class', r.ev_class
		FROM pg_rewrite r WHERE r.rulename = '_RETURN'
		UNION ALL
		SELECT 'pg_class', c.conindid, 'pg_constraint', c.oid
		FROM pg_constraint c WHERE c.contype IN ('p', 'u', 'x') AND c.conindid <> 0
		UNION ALL
		SELECT 'pg_class', d.objid, 'pg_class', d.refobjid
		FROM pg_depend d JOIN pg_class c ON c.oid = d.objid AND c.relkind = 'S'
		WHERE d.classid = 'pg_class'::regclass AND d.refclassid = 'pg_class'::regclass
		  AND d.deptype = 'i' AND d.refobjsubid > 0
		UNION ALL
		SELECT 'pg_class', i.inhrelid, 'pg_class', i.inhparent
		FROM pg_inherits i JOIN pg_class c ON c.oid = i.inhrelid AND c.relkind IN ('i', 'I')
	`).Scan(&aliases).Error
	if err != nil {
		return nil, fmt.Errorf("read catalog aliases: %w", err)
	}
	var dependencies []catalogDependency
	err = db.Raw(`
		SELECT d.classid::regclass::text AS class, d.objid AS oid,
		       d.refclassid::regclass::text AS ref_class, d.refobjid AS ref_oid,
		       d.deptype::text AS kind
		FROM pg_depend d
		WHERE d.classid IN ('pg_namespace'::regclass, 'pg_class'::regclass,
		    'pg_type'::regclass, 'pg_proc'::regclass, 'pg_attrdef'::regclass,
		    'pg_constraint'::regclass, 'pg_rewrite'::regclass, 'pg_trigger'::regclass)
	`).Scan(&dependencies).Error
	if err != nil {
		return nil, fmt.Errorf("read catalog dependencies: %w", err)
	}
	aliasMap := make(map[models.CatalogAddress]models.CatalogAddress, len(aliases))
	for _, a := range aliases {
		aliasMap[address(a.Class, a.OID)] = address(a.RefClass, a.RefOID)
	}
	return orderPostgreSQLSteps(steps, aliasMap, dependencies, func(a models.CatalogAddress) string {
		// Only called for an unresolved user object, to give an actionable error.
		var description string
		if err := db.Raw("SELECT pg_describe_object(?::regclass, ?::oid, 0)", a.Class, a.OID).Scan(&description).Error; err != nil || description == "" {
			return fmt.Sprintf("%s OID %d", a.Class, a.OID)
		}
		return description
	})
}

func orderPostgreSQLSteps(steps models.RunOrder, aliases map[models.CatalogAddress]models.CatalogAddress, dependencies []catalogDependency, describe func(models.CatalogAddress) string) (models.RunOrder, error) {
	byAddress := make(map[models.CatalogAddress]int)
	byFile := make(map[string]int)
	for i, step := range steps {
		if step.Phase != preData && step.Phase != postData {
			return nil, fmt.Errorf("invalid phase %q for %s", step.Phase, step.File)
		}
		if step.Address.Class != "" && step.Address.OID == 0 {
			return nil, fmt.Errorf("missing catalog OID for %s", step.File)
		}
		if _, exists := byFile[step.File]; exists {
			return nil, fmt.Errorf("duplicate script %s", step.File)
		}
		byFile[step.File] = i
		if step.Address.OID != 0 {
			if _, exists := byAddress[step.Address]; exists {
				return nil, fmt.Errorf("duplicate catalog address for %s", step.File)
			}
			byAddress[step.Address] = i
		}
	}
	resolve := func(a models.CatalogAddress) (int, bool) {
		seen := make(map[models.CatalogAddress]bool)
		for a.OID != 0 && !seen[a] {
			if i, ok := byAddress[a]; ok {
				return i, true
			}
			seen[a] = true
			a = aliases[a]
		}
		return 0, false
	}
	requires := make([]map[int]bool, len(steps))
	for i := range steps {
		requires[i] = make(map[int]bool)
	}
	add := func(i, j int) {
		if i != j {
			requires[i][j] = true
		}
	}
	for i, step := range steps {
		for _, a := range step.Requires {
			j, ok := resolve(a)
			if !ok {
				return nil, fmt.Errorf("%s requires an unscripted object %s OID %d", step.File, a.Class, a.OID)
			}
			add(i, j)
		}
	}
	for _, dep := range dependencies {
		i, ok := resolve(address(dep.Class, dep.OID))
		if !ok {
			continue
		}
		// Sequence ownership is restored in a separate script after the table.
		if strings.HasPrefix(steps[i].File, "Sequences/") && dep.Class == "pg_class" && (dep.Kind == "a" || dep.Kind == "i") && dep.RefClass == "pg_class" {
			continue
		}
		ref := address(dep.RefClass, dep.RefOID)
		if j, ok := resolve(ref); ok {
			add(i, j)
			continue
		}
		// PostgreSQL reserves OIDs below 16384 for built-in objects. An
		// unexported user object cannot safely be assumed to exist on restore.
		if dep.RefOID >= 16384 && dep.Kind != "p" {
			return nil, fmt.Errorf("%s depends on unsupported or unexported %s", steps[i].File, describe(ref))
		}
	}
	// Refresh populated materialized views after their underlying materialized
	// views, including dependencies through ordinary views and functions.
	refresh := make(map[int]int)
	for i, step := range steps {
		if step.RefreshOf.OID != 0 {
			if view, ok := resolve(step.RefreshOf); ok {
				refresh[view] = i
			}
		}
	}
	for view, i := range refresh {
		seen := make(map[int]bool)
		var visit func(int)
		visit = func(n int) {
			if seen[n] {
				return
			}
			seen[n] = true
			if j, ok := refresh[n]; ok && n != view {
				add(i, j)
			}
			for j := range requires[n] {
				visit(j)
			}
		}
		visit(view)
	}
	for i, deps := range requires {
		for j := range deps {
			if steps[i].Phase == preData && steps[j].Phase == postData {
				return nil, fmt.Errorf("%s must be created before data but depends on post-data script %s", steps[i].File, steps[j].File)
			}
		}
	}
	remaining := make([]int, len(steps))
	dependents := make([][]int, len(steps))
	ready := make([]int, 0)
	for i, deps := range requires {
		remaining[i] = len(deps)
		for j := range deps {
			dependents[j] = append(dependents[j], i)
		}
		if len(deps) == 0 {
			ready = append(ready, i)
		}
	}
	sortReady := func() {
		sort.Slice(ready, func(i, j int) bool {
			a, b := steps[ready[i]], steps[ready[j]]
			if a.Phase != b.Phase {
				return a.Phase == preData
			}
			return a.File < b.File
		})
	}
	sortReady()
	ordered := make(models.RunOrder, 0, len(steps))
	for len(ready) > 0 {
		i := ready[0]
		ready = ready[1:]
		step := steps[i]
		step.Order = len(ordered) + 1
		ordered = append(ordered, step)
		for _, j := range dependents[i] {
			remaining[j]--
			if remaining[j] == 0 {
				ready = append(ready, j)
			}
		}
		sortReady()
	}
	if len(ordered) != len(steps) {
		blocked := make([]string, 0)
		for i, n := range remaining {
			if n > 0 {
				blocked = append(blocked, steps[i].File)
			}
		}
		sort.Strings(blocked)
		return nil, fmt.Errorf("PostgreSQL schema dependency cycle blocks: %s", strings.Join(blocked, ", "))
	}
	return ordered, nil
}
