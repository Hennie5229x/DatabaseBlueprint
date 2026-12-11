package database

import (
	"blueprint/models"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func PostgreSQLConnect(conn models.Connection) (*gorm.DB, error) {
	return PostgreSQLConnectToDatabase(conn, conn.Database)
}

func PostgreSQLConnectToDatabase(conn models.Connection, databaseName string) (*gorm.DB, error) {
	port := conn.Port
	if port == "" {
		port = "5432"
	}
	dsn := fmt.Sprintf("host=%s port=%s user=%s password=%s dbname=%s sslmode=prefer",
		quotePostgreSQLDSNValue(conn.Server), port,
		quotePostgreSQLDSNValue(conn.User), quotePostgreSQLDSNValue(conn.Password),
		quotePostgreSQLDSNValue(databaseName))

	logger := gormlogger.New(
		log.New(os.Stdout, "\r\n", log.LstdFlags),
		gormlogger.Config{
			SlowThreshold:             200 * time.Millisecond,
			LogLevel:                  gormlogger.Error,
			IgnoreRecordNotFoundError: true,
			Colorful:                  false,
		},
	)
	return gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger})
}

func quotePostgreSQLDSNValue(value string) string {
	// pgx keyword DSNs use single-quoted values with backslash escaping.
	value = strings.ReplaceAll(value, `\`, `\\`)
	value = strings.ReplaceAll(value, `'`, `\'`)
	return "'" + value + "'"
}

func PostgreSQLDatabaseExists(db *gorm.DB, databaseName string) (bool, error) {
	var exists bool
	err := db.Raw("SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = ?)", databaseName).Scan(&exists).Error
	return exists, err
}

type PostgreSQLDatabaseMetadata struct {
	Encoding      string `json:"encoding"`
	Collation     string `json:"collation"`
	CharacterType string `json:"character_type"`
}

func PostgreSQLReadDatabaseMetadata(db *gorm.DB) (PostgreSQLDatabaseMetadata, error) {
	var metadata PostgreSQLDatabaseMetadata
	err := db.Raw(`
		SELECT pg_encoding_to_char(d.encoding) AS encoding,
		       d.datcollate AS collation,
		       d.datctype AS character_type
		FROM pg_database AS d
		WHERE d.datname = current_database()
	`).Scan(&metadata).Error
	return metadata, err
}

func PostgreSQLCreateDatabase(db *gorm.DB, databaseName string, metadata PostgreSQLDatabaseMetadata) error {
	statement := "CREATE DATABASE " + QuotePostgreSQLIdentifier(databaseName)
	options := make([]string, 0, 3)
	if metadata.Encoding != "" {
		options = append(options, "ENCODING = "+QuotePostgreSQLLiteral(metadata.Encoding))
	}
	if metadata.Collation != "" {
		options = append(options, "LC_COLLATE = "+QuotePostgreSQLLiteral(metadata.Collation))
	}
	if metadata.CharacterType != "" {
		options = append(options, "LC_CTYPE = "+QuotePostgreSQLLiteral(metadata.CharacterType))
	}
	if len(options) > 0 {
		statement += " WITH TEMPLATE = template0 " + strings.Join(options, " ")
	}
	return db.Exec(statement).Error
}

func PostgreSQLDropDatabase(db *gorm.DB, databaseName string) error {
	if err := db.Exec("SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = ? AND pid <> pg_backend_pid()", databaseName).Error; err != nil {
		return err
	}
	return db.Exec("DROP DATABASE " + QuotePostgreSQLIdentifier(databaseName)).Error
}

func QuotePostgreSQLIdentifier(identifier string) string {
	return `"` + strings.ReplaceAll(identifier, `"`, `""`) + `"`
}

func QuotePostgreSQLLiteral(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}
