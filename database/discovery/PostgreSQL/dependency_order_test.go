package postgresql

import (
	"blueprint/database/discovery/PostgreSQL/models"
	"strings"
	"testing"
)

func TestPostgreSQLDependencyOrder(t *testing.T) {
	table := schemaStep("Tables/t.sql", "table", "pg_class", 10, preData)
	fn := schemaStep("Functions/f.sql", "function", "pg_proc", 20, preData)
	def := schemaStep("ColumnDefaults/d.sql", "default", "pg_attrdef", 30, preData)
	view := schemaStep("Views/v.sql", "view", "pg_class", 40, preData)
	index := schemaStep("Indexes/i.sql", "index", "pg_class", 50, postData)
	fk := schemaStep("ForeignKeys/f.sql", "fk", "pg_constraint", 60, postData)
	// The function uses the table's implicit row type. The view uses a
	// rewrite rule, which represents the view's SELECT.
	aliases := map[models.CatalogAddress]models.CatalogAddress{
		address("pg_type", 11):    address("pg_class", 10),
		address("pg_rewrite", 41): address("pg_class", 40),
	}
	deps := []catalogDependency{
		{Class: "pg_proc", OID: 20, RefClass: "pg_type", RefOID: 11},
		{Class: "pg_attrdef", OID: 30, RefClass: "pg_proc", RefOID: 20},
		{Class: "pg_attrdef", OID: 30, RefClass: "pg_class", RefOID: 10},
		{Class: "pg_rewrite", OID: 41, RefClass: "pg_proc", RefOID: 20},
		{Class: "pg_class", OID: 50, RefClass: "pg_class", RefOID: 10},
		{Class: "pg_constraint", OID: 60, RefClass: "pg_class", RefOID: 50},
	}
	steps := models.RunOrder{fk, def, view, index, fn, table}
	got, err := orderPostgreSQLSteps(steps, aliases, deps, func(a models.CatalogAddress) string { return a.Class })
	if err != nil {
		t.Fatal(err)
	}
	positions := make(map[string]int)
	for i, step := range got {
		positions[step.File] = i
		if step.Order != i+1 {
			t.Fatalf("order for %s = %d", step.File, step.Order)
		}
	}
	for _, pair := range [][2]string{
		{table.File, fn.File}, {fn.File, def.File}, {fn.File, view.File},
		{table.File, index.File}, {index.File, fk.File},
	} {
		if positions[pair[0]] >= positions[pair[1]] {
			t.Errorf("%s must precede %s: %v", pair[0], pair[1], got)
		}
	}
	reversed := models.RunOrder{table, fn, index, view, def, fk}
	again, err := orderPostgreSQLSteps(reversed, aliases, deps, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := range got {
		if got[i].File != again[i].File {
			t.Fatalf("non-deterministic order: %v and %v", got, again)
		}
	}
}

func TestPostgreSQLDependencyOrderErrors(t *testing.T) {
	a := schemaStep("a.sql", "a", "pg_class", 10, preData)
	b := schemaStep("b.sql", "b", "pg_proc", 20, preData)
	describe := func(a models.CatalogAddress) string { return a.Class }
	tests := []struct {
		name  string
		steps models.RunOrder
		deps  []catalogDependency
		want  string
	}{
		{"cycle", models.RunOrder{a, b}, []catalogDependency{
			{Class: "pg_class", OID: 10, RefClass: "pg_proc", RefOID: 20},
			{Class: "pg_proc", OID: 20, RefClass: "pg_class", RefOID: 10},
		}, "cycle"},
		{"unexported", models.RunOrder{a}, []catalogDependency{
			{Class: "pg_class", OID: 10, RefClass: "pg_collation", RefOID: 20000},
		}, "unsupported or unexported pg_collation"},
		{"missing explicit", models.RunOrder{dependentStep("x.sql", "x", preData, address("pg_class", 99))}, nil, "unscripted"},
		{"post dependency", models.RunOrder{a, schemaStep("b.sql", "b", "pg_proc", 20, postData)}, []catalogDependency{
			{Class: "pg_class", OID: 10, RefClass: "pg_proc", RefOID: 20},
		}, "post-data"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := orderPostgreSQLSteps(tc.steps, nil, tc.deps, describe)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestMaterializedViewRefreshOrder(t *testing.T) {
	first := schemaStep("MaterializedViews/a.sql", "a", "pg_class", 10, preData)
	via := schemaStep("Views/v.sql", "v", "pg_class", 20, preData)
	second := schemaStep("MaterializedViews/b.sql", "b", "pg_class", 30, preData)
	refreshA := dependentStep("Refresh/z.sql", "refresh a", postData, address("pg_class", 10))
	refreshA.RefreshOf = address("pg_class", 10)
	refreshB := dependentStep("Refresh/a.sql", "refresh b", postData, address("pg_class", 30))
	refreshB.RefreshOf = address("pg_class", 30)
	deps := []catalogDependency{
		{Class: "pg_class", OID: 20, RefClass: "pg_class", RefOID: 10},
		{Class: "pg_class", OID: 30, RefClass: "pg_class", RefOID: 20},
	}
	got, err := orderPostgreSQLSteps(models.RunOrder{refreshB, second, via, refreshA, first}, nil, deps, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got[len(got)-2].File != refreshA.File || got[len(got)-1].File != refreshB.File {
		t.Fatalf("refresh order = %v", got)
	}
}
