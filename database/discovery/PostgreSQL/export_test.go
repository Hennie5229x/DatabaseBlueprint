package postgresql

import (
	"blueprint/database"
	"blueprint/database/discovery/PostgreSQL/models"
	"os"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestReadPostgreSQLSequenceState(t *testing.T) {
	dsn := os.Getenv("BLUEPRINT_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set BLUEPRINT_TEST_POSTGRES_DSN to run the PostgreSQL integration test")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	tx := db.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	defer tx.Rollback()

	sequence := models.Sequence{SchemaName: "pg_temp", Name: `odd"sequence`}
	qualified := database.QuotePostgreSQLIdentifier(sequence.SchemaName) + "." + database.QuotePostgreSQLIdentifier(sequence.Name)
	if err := tx.Exec("CREATE TEMP SEQUENCE " + database.QuotePostgreSQLIdentifier(sequence.Name) + " START WITH 7").Error; err != nil {
		t.Fatal(err)
	}
	check := func(value string, called bool) {
		t.Helper()
		state, err := readPostgreSQLSequenceState(tx, sequence)
		if err != nil {
			t.Fatal(err)
		}
		want := models.SequenceState{SchemaName: sequence.SchemaName, Name: sequence.Name, LastValue: value, IsCalled: called}
		if state != want {
			t.Fatalf("sequence state = %+v, want %+v", state, want)
		}
	}
	check("7", false)
	if err := tx.Exec("SELECT pg_catalog.setval(?::regclass, 42, true)", qualified).Error; err != nil {
		t.Fatal(err)
	}
	check("42", true)
}
