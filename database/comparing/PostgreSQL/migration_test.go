package postgresql

import (
	"strings"
	"testing"
)

func testColumn(name string) Column {
	return Column{Name: name, DataType: "text", Nullable: true, Storage: "x", DefaultStorage: "x", StatisticsTarget: -1}
}

func testSnapshot(columns ...Column) Snapshot {
	name := TableName{Schema: "public", Name: "account"}
	return Snapshot{
		Database: "test_target",
		Tables:   map[TableName]*Table{name: {Simple: true, Columns: columns}},
		Objects:  map[ObjectKey]string{{Kind: "relation", Schema: "public", Name: "account"}: "ordinary"},
	}
}

func TestBuildPlanColumnChanges(t *testing.T) {
	id, note := testColumn("id"), testColumn("note")
	old := testColumn("status")
	old.Default = "'new'::text"
	updated := old
	updated.Default = "'active'::text"
	plan := BuildPlan(testSnapshot(id, updated, note), testSnapshot(id, old), Options{})
	if len(plan.Reviews) != 0 || len(plan.Changes) != 2 {
		t.Fatalf("unexpected plan: %+v", plan)
	}
	sql := plan.SQL()
	for _, want := range []string{
		"SET DEFAULT 'active'::text",
		`ADD COLUMN "note" text;`,
		"wrong target database",
		"BEGIN;",
		"COMMIT;",
	} {
		if !strings.Contains(sql, want) {
			t.Errorf("missing %q in %s", want, sql)
		}
	}
}

func TestDropColumnRequiresOptInAndChecksDependencies(t *testing.T) {
	id, legacy := testColumn("id"), testColumn("legacy")
	source, target := testSnapshot(id), testSnapshot(id, legacy)
	blocked := BuildPlan(source, target, Options{})
	if len(blocked.Reviews) != 1 || !strings.Contains(blocked.SQL(), "RAISE EXCEPTION") {
		t.Fatalf("drop should be blocked: %+v", blocked)
	}
	allowed := BuildPlan(source, target, Options{AllowDropColumns: true})
	if len(allowed.Reviews) != 0 || len(allowed.Changes) != 1 ||
		!strings.Contains(allowed.SQL(), "ACCESS EXCLUSIVE MODE") ||
		!strings.Contains(allowed.SQL(), `DROP COLUMN "legacy" RESTRICT`) {
		t.Fatalf("opt-in drop should have a guard: %+v", allowed)
	}
	legacy.DropDependencies = "index account_legacy_idx"
	dependent := BuildPlan(source, testSnapshot(id, legacy), Options{AllowDropColumns: true})
	if len(dependent.Reviews) != 1 || len(dependent.Changes) != 0 {
		t.Fatalf("dependent drop must stay blocked: %+v", dependent)
	}
}

func TestUnsafeChangesAreBlockedTogether(t *testing.T) {
	old := testColumn("value")
	newType := old
	newType.DataType = "integer"
	required := testColumn("required")
	required.Nullable = false
	plan := BuildPlan(testSnapshot(newType, required), testSnapshot(old), Options{})
	if len(plan.Reviews) != 2 || !strings.Contains(plan.SQL(), "RAISE EXCEPTION") {
		t.Fatalf("unsafe changes should block the script: %+v", plan)
	}

	relaxed := old
	relaxed.Nullable = false
	plan = BuildPlan(testSnapshot(relaxed), testSnapshot(old), Options{})
	if len(plan.Reviews) == 0 {
		t.Fatal("tightening nullability should require review")
	}
	plan = BuildPlan(testSnapshot(old), testSnapshot(relaxed), Options{})
	if len(plan.Reviews) != 0 || !strings.Contains(plan.SQL(), "DROP NOT NULL") {
		t.Fatalf("relaxing nullability should be supported: %+v", plan)
	}
}

func TestOtherSchemaChangesAndReorderingRequireReview(t *testing.T) {
	a, b := testColumn("a"), testColumn("b")
	source, target := testSnapshot(b, a), testSnapshot(a, b)
	source.Objects[ObjectKey{Kind: "index", Schema: "public", Parent: "account", Name: "idx"}] = "definition"
	plan := BuildPlan(source, target, Options{})
	if len(plan.Reviews) != 2 || !strings.Contains(plan.SQL(), "RAISE EXCEPTION") {
		t.Fatalf("unsupported changes should be blocked: %+v", plan)
	}
}

func TestQuotingAndComments(t *testing.T) {
	col := testColumn("odd\"column")
	col.HasComment = true
	col.Comment = "it's " + string(rune(92)) + "quoted"
	plan := BuildPlan(testSnapshot(col), testSnapshot(), Options{})
	sql := plan.SQL()
	expectedComment := "E'it''s " + strings.Repeat(string(rune(92)), 2) + "quoted'"
	if !strings.Contains(sql, "odd\"\"column") || !strings.Contains(sql, expectedComment) {
		t.Fatalf("incorrect quoting: %s", sql)
	}
	if got := comment("one\rSELECT 1;\ntwo"); got != "-- one\n-- SELECT 1;\n-- two\n" {
		t.Fatalf("unsafe comment: %q", got)
	}
	if got := dollarQuote("contains $blueprint$"); !strings.HasPrefix(got, "$blueprint_$") {
		t.Fatalf("unsafe dollar quote: %q", got)
	}
}
