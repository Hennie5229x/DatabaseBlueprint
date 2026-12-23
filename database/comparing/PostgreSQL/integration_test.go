package postgresql

import (
	"blueprint/database"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// This test creates and drops uniquely named databases. Point the DSN only at
// a disposable PostgreSQL server with permission to create databases.
func TestMigrationAgainstPostgreSQL(t *testing.T) {
	dsn := os.Getenv("BLUEPRINT_MIGRATION_TEST_DSN")
	if dsn == "" {
		t.Skip("set BLUEPRINT_MIGRATION_TEST_DSN to a disposable PostgreSQL server")
	}
	config, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	open := func(name string) *gorm.DB {
		t.Helper()
		cfg := config.Copy()
		if name != "" {
			cfg.Database = name
		}
		pool := stdlib.OpenDB(*cfg)
		pool.SetMaxOpenConns(1)
		db, err := gorm.Open(postgres.New(postgres.Config{Conn: pool}), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
		if err != nil {
			_ = pool.Close()
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = pool.Close() })
		return db
	}
	admin := open("")
	newDatabase := func() *gorm.DB {
		t.Helper()
		var random [10]byte
		if _, err := rand.Read(random[:]); err != nil {
			t.Fatal(err)
		}
		name := "blueprint_migration_test_" + hex.EncodeToString(random[:])
		if err := admin.Exec("CREATE DATABASE " + database.QuotePostgreSQLIdentifier(name)).Error; err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := admin.Exec("DROP DATABASE " + database.QuotePostgreSQLIdentifier(name)).Error; err != nil {
				t.Errorf("drop test database %s: %v", name, err)
			}
		})
		return open(name)
	}
	source, target := newDatabase(), newDatabase()
	exec := func(db *gorm.DB, sql string) {
		t.Helper()
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	queryInt := func(db *gorm.DB, sql string) int {
		t.Helper()
		var value int
		if err := db.Raw(sql).Scan(&value).Error; err != nil {
			t.Fatal(err)
		}
		return value
	}
	plan := func(allow bool) Plan {
		t.Helper()
		s, err := ReadSnapshot(source)
		if err != nil {
			t.Fatal(err)
		}
		targetSnapshot, err := ReadSnapshot(target)
		if err != nil {
			t.Fatal(err)
		}
		return BuildPlan(s, targetSnapshot, Options{AllowDropColumns: allow})
	}
	expectFailure := func(db *gorm.DB, sql string) {
		t.Helper()
		if err := db.Exec(sql).Error; err == nil {
			t.Fatal("expected script to fail")
		}
		_ = db.Exec("ROLLBACK").Error
	}

	fixture := `CREATE TABLE public.sample (id integer PRIMARY KEY, legacy text, name text NOT NULL);
		INSERT INTO public.sample VALUES (1, 'keep', 'Ada'), (2, 'also keep', 'Lin');
		CREATE VIEW public.sample_view AS SELECT id FROM public.sample;
		CREATE TYPE public.color AS ENUM ('red', 'blue');
		CREATE FUNCTION public.answer() RETURNS integer LANGUAGE sql IMMUTABLE AS 'SELECT 42';
		CREATE TABLE public.events (id integer) PARTITION BY RANGE (id);
		CREATE TABLE public.events_0 PARTITION OF public.events FOR VALUES FROM (0) TO (10);`
	exec(source, fixture)
	exec(target, fixture)
	if p := plan(false); len(p.Changes) != 0 || len(p.Reviews) != 0 {
		t.Fatalf("identical schemas: %+v", p)
	}

	exec(source, "ALTER TABLE public.sample ADD COLUMN note text NOT NULL DEFAULT 'pending'; COMMENT ON COLUMN public.sample.note IS 'reviewer''s note';")
	add := plan(false)
	if len(add.Reviews) != 0 || len(add.Changes) != 2 {
		t.Fatalf("add column: %+v", add)
	}
	expectFailure(source, add.SQL()) // The target name guard protects the source.
	expectFailure(target, strings.Replace(add.SQL(), "\nCOMMIT;", "\nSELECT 1/0;\nCOMMIT;", 1))
	if p := plan(false); len(p.Reviews) != 0 || len(p.Changes) != 2 {
		t.Fatalf("failed transaction should roll back the added column: %+v", p)
	}
	exec(target, add.SQL())
	if got := queryInt(target, "SELECT count(*) FROM public.sample WHERE note = 'pending' AND legacy IS NOT NULL"); got != 2 {
		t.Fatalf("backfilled rows = %d, want 2", got)
	}
	if p := plan(false); len(p.Changes) != 0 || len(p.Reviews) != 0 {
		t.Fatalf("schemas after add: %+v", p)
	}
	exec(source, "ALTER TABLE public.sample ALTER COLUMN name DROP NOT NULL, ALTER COLUMN name SET DEFAULT 'unknown';")
	adjust := plan(false)
	if len(adjust.Reviews) != 0 || len(adjust.Changes) != 2 {
		t.Fatalf("default and nullability: %+v", adjust)
	}
	exec(target, adjust.SQL())
	if p := plan(false); len(p.Changes) != 0 || len(p.Reviews) != 0 {
		t.Fatalf("schemas after nullability change: %+v", p)
	}

	exec(source, "ALTER TABLE public.sample DROP COLUMN legacy;")
	blocked := plan(false)
	if len(blocked.Reviews) == 0 {
		t.Fatal("drop should require opt-in")
	}
	expectFailure(target, blocked.SQL())
	if got := queryInt(target, "SELECT count(*) FROM public.sample WHERE legacy IS NOT NULL"); got != 2 {
		t.Fatalf("blocked drop changed %d rows", got)
	}

	allowed := plan(true)
	if len(allowed.Reviews) != 0 || len(allowed.Changes) != 1 {
		t.Fatalf("allowed drop: %+v", allowed)
	}
	exec(target, "CREATE INDEX sample_legacy_idx ON public.sample(legacy);")
	expectFailure(target, allowed.SQL()) // Dependency added after the plan was generated.
	if p := plan(true); len(p.Reviews) == 0 || !strings.Contains(fmt.Sprint(p.Reviews), "dependent objects") {
		t.Fatalf("dependent column should remain blocked: %+v", p)
	}
	exec(target, "DROP INDEX public.sample_legacy_idx;")
	exec(target, allowed.SQL())
	if got := queryInt(target, "SELECT count(*) FROM public.sample WHERE note = 'pending'"); got != 2 {
		t.Fatalf("remaining rows = %d, want 2", got)
	}
	if p := plan(false); len(p.Changes) != 0 || len(p.Reviews) != 0 {
		t.Fatalf("schemas after drop: %+v", p)
	}

	exec(source, "ALTER TABLE public.sample ADD COLUMN required text NOT NULL DEFAULT 'seed'; ALTER TABLE public.sample ALTER COLUMN required DROP DEFAULT;")
	if p := plan(false); len(p.Reviews) == 0 || !strings.Contains(p.SQL(), "backfill") {
		t.Fatalf("required column without default should be blocked: %+v", p)
	}
	exec(source, "ALTER TABLE public.sample DROP COLUMN required; ALTER TABLE public.sample ALTER COLUMN name TYPE varchar(50);")
	if p := plan(false); len(p.Reviews) == 0 || !strings.Contains(p.SQL(), "Type, collation") {
		t.Fatalf("type change should be blocked: %+v", p)
	}
}
