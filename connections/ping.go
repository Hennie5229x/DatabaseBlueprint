package connections

import (
	"blueprint/models"
	"fmt"
	"strings"
)

func PadRight(text string, width int) string {
	if len(text) >= width {
		return text
	}

	return text + strings.Repeat(" ", width-len(text))
}

func Test(input models.CommandInput) error {
	if len(input.Arguments) == 0 {
		return fmt.Errorf("connection name required")
	}
	_, conn := GetConnection(input.Arguments[0])
	if conn == nil {
		return fmt.Errorf("connection not found")
	}
	db, err := Connect(*conn)
	if err != nil {
		return err
	}
	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	defer sqlDB.Close()
	if err := sqlDB.Ping(); err != nil {
		return err
	}
	fmt.Println("✅ Connected!")
	return nil
}
