package comparing

import (
	"blueprint/connections"
	"blueprint/database"
	postgresql "blueprint/database/comparing/PostgreSQL"
	sqlserverComparing "blueprint/database/comparing/SQLServer"
	"blueprint/database/scripting"
	"blueprint/models"
	"fmt"
	"path/filepath"
	"strings"

	"gorm.io/gorm"
)

func Compare(input models.CommandInput) error {
	if len(input.Arguments) != 2 {
		return fmt.Errorf("a source and target connection are required")
	}
	sourceArg, targetArg := input.Arguments[0], input.Arguments[1]
	sourceID, source := connections.GetConnection(sourceArg)
	targetID, target := connections.GetConnection(targetArg)
	if source == nil || target == nil {
		return fmt.Errorf("source and target connections must exist")
	}
	if sourceID == targetID {
		return fmt.Errorf("source and target must be different connections")
	}
	if source.Type != target.Type {
		return fmt.Errorf("source and target database types must match")
	}
	if source.Type != models.SqlServer && source.Type != models.PostgreSql {
		return fmt.Errorf("compare is not supported for %s", source.Type)
	}
	allowDropColumns := input.Flags["allow-drop-columns"]
	if allowDropColumns && source.Type != models.PostgreSql {
		return fmt.Errorf("--allow-drop-columns is supported for PostgreSQL only")
	}

	// Connection names also determine the output filename. Reject path components.
	if strings.ContainsAny(sourceArg+targetArg, `/\`) {
		return fmt.Errorf("connection names cannot contain path separators when generating migrations")
	}
	outputPath := filepath.Join("Migrations", sourceArg+"-to-"+targetArg+".sql")
	connectionDetails := fmt.Sprintf(
		"Source (desired): %s\nServer: %s\nPort: %s\nDatabase: %s\nUser: %s\n\nTarget (to migrate): %s\nServer: %s\nPort: %s\nDatabase: %s\nUser: %s",
		sourceArg, source.Server, source.Port, source.Database, source.User,
		targetArg, target.Server, target.Port, target.Database, target.User,
	)
	if !scripting.AskYesNo(fmt.Sprintf("%s\n\nGenerate a migration for the target using the source schema?\nOutput: %s", connectionDetails, outputPath), false) {
		return nil
	}

	dbSource, err := database.Connect(*source)
	if err != nil {
		return fmt.Errorf("connect to source: %w", err)
	}
	defer closeDatabase(dbSource)
	dbTarget, err := database.Connect(*target)
	if err != nil {
		return fmt.Errorf("connect to target: %w", err)
	}
	defer closeDatabase(dbTarget)

	switch source.Type {
	case models.SqlServer:
		sqlserverComparing.Init(dbSource, dbTarget, outputPath)
	case models.PostgreSql:
		plan, err := postgresql.GenerateMigration(dbSource, dbTarget, outputPath, postgresql.Options{AllowDropColumns: allowDropColumns})
		if err != nil {
			return fmt.Errorf("generate migration script: %w", err)
		}
		fmt.Printf("Migration script written to %s\n", outputPath)
		fmt.Printf("%d proposed changes, %d items requiring review.\n", len(plan.Changes), len(plan.Reviews))
		for _, warning := range plan.Warnings {
			fmt.Printf("Warning: %s\n", warning)
		}
		if len(plan.Reviews) > 0 {
			fmt.Println("The script is blocked until the review items are resolved.")
			return fmt.Errorf("migration requires manual review")
		}
	}
	return nil
}

func closeDatabase(db *gorm.DB) {
	if pool, err := db.DB(); err == nil {
		_ = pool.Close()
	}
}
