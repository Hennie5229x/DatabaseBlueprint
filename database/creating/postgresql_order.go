package creating

import (
	"blueprint/cli/spinner"
	pgmodels "blueprint/database/discovery/PostgreSQL/models"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gorm.io/gorm"
)

// Older exports have no phases and continue to use the legacy restore path.
func loadPostgreSQLRunOrder(directory string) (pgmodels.RunOrder, bool, error) {
	contents, err := os.ReadFile(filepath.Join(directory, "RunOrder.json"))
	if err != nil {
		return nil, false, err
	}
	var order pgmodels.RunOrder
	if err := json.Unmarshal(contents, &order); err != nil {
		return nil, false, fmt.Errorf("read PostgreSQL run order: %w", err)
	}
	phased := false
	for _, item := range order {
		phased = phased || item.Phase != ""
	}
	if !phased {
		return order, false, nil
	}
	seen := make(map[string]bool)
	post := false
	for i, item := range order {
		if item.Order != i+1 || (item.Phase != "pre_data" && item.Phase != "post_data") {
			return nil, false, fmt.Errorf("invalid PostgreSQL run order at %s", item.File)
		}
		if item.Phase == "post_data" {
			post = true
		} else if post {
			return nil, false, fmt.Errorf("pre-data script %s follows a post-data script", item.File)
		}
		clean := filepath.Clean(filepath.FromSlash(item.File))
		if item.File == "" || filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) || seen[clean] {
			return nil, false, fmt.Errorf("invalid or duplicate PostgreSQL script %q", item.File)
		}
		seen[clean] = true
		if info, err := os.Stat(filepath.Join(directory, clean)); err != nil || !info.Mode().IsRegular() {
			return nil, false, fmt.Errorf("missing or invalid PostgreSQL script %s", item.File)
		}
	}
	return order, true, nil
}

func executePostgreSQLPhase(db *gorm.DB, directory string, order pgmodels.RunOrder, phase string) error {
	items := make(pgmodels.RunOrder, 0)
	for _, item := range order {
		if item.Phase == phase {
			items = append(items, item)
		}
	}
	label, action := "Schema", "Creating schema"
	type report struct {
		label, action, result string
		count                 int
		duration              time.Duration
	}
	reports := []report{
		{label: "Foreign Keys", action: "Applying foreign keys", result: "foreign keys applied"},
		{label: "Indexes", action: "Applying indexes", result: "indexes applied"},
		{label: "Triggers", action: "Creating triggers", result: "triggers created"},
		{label: "Trigger States", action: "Restoring trigger states", result: "trigger states restored"},
		{label: "Materialized Views", action: "Refreshing materialized views", result: "materialized views refreshed"},
		{label: "Post-data", action: "Creating post-data objects", result: "objects created"},
	}
	reportIndex := func(file string) int {
		for i, prefix := range []string{"ForeignKeys/", "Indexes/", "Triggers/", "TriggerStates/", "MaterializedViewRefresh/"} {
			if strings.HasPrefix(filepath.ToSlash(file), prefix) {
				return i
			}
		}
		return len(reports) - 1
	}
	firstReport := -1
	if phase == "post_data" {
		for _, item := range items {
			i := reportIndex(item.File)
			if firstReport < 0 || i < firstReport {
				firstReport = i
			}
		}
		if firstReport < 0 {
			return nil
		}
		label, action = reports[firstReport].label, reports[firstReport].action
	}
	progress := spinner.New(label, action)
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SET LOCAL search_path TO pg_catalog").Error; err != nil {
			return err
		}
		// String-bodied routines may refer to objects created later. PostgreSQL
		// validates those references at execution time, as with pg_dump restores.
		if err := tx.Exec("SET LOCAL check_function_bodies TO off").Error; err != nil {
			return err
		}
		for i, item := range items {
			progress.Update(fmt.Sprintf("[%d/%d] %s", i+1, len(items), item.Name))
			start := time.Now()
			sql, err := os.ReadFile(filepath.Join(directory, filepath.FromSlash(item.File)))
			if err != nil {
				return err
			}
			if err := tx.Exec(string(sql)).Error; err != nil {
				return fmt.Errorf("execute %s: %w", item.File, err)
			}
			if phase == "post_data" {
				r := &reports[reportIndex(item.File)]
				r.count++
				r.duration += time.Since(start)
			}
		}
		return nil
	})
	if err != nil {
		progress.Stop("Failed")
		return err
	}
	if phase == "post_data" {
		for i, r := range reports {
			if r.count == 0 {
				continue
			}
			p := progress
			if i != firstReport {
				p = spinner.New(r.label, r.action)
			}
			p.StopWithDuration(fmt.Sprintf("%d %s", r.count, r.result), r.duration)
		}
	} else {
		progress.Stop(fmt.Sprintf("%d objects created", len(items)))
	}
	return nil
}
