package connections

import (
	"blueprint/database"
	"blueprint/models"
	"errors"
	"fmt"
	"os"

	"github.com/charmbracelet/huh"
	"github.com/charmbracelet/x/term"
	"github.com/joho/godotenv"
	"gorm.io/gorm"
)

func Connect(conn models.Connection) (*gorm.DB, error) {
	resolved, err := ResolvePassword(conn)
	if err != nil {
		return nil, err
	}
	return database.Connect(resolved)
}

// ResolvePassword keeps prompted credentials in memory unless the user opts in to saving.
func ResolvePassword(conn models.Connection) (models.Connection, error) {
	password, err := resolvePassword(conn, ".env", func(connectionName, envName string) (string, error) {
		password, save, err := promptForPassword(connectionName, envName)
		if err != nil || !save {
			return password, err
		}
		config, err := LoadConnections()
		if err != nil {
			return "", err
		}
		current := FindConnectionById(config, conn.Id)
		if current == nil {
			return "", fmt.Errorf("cannot save password because connection %q no longer exists", conn.Name)
		}
		updated := *current
		if err := StorePassword(&updated, password); err != nil {
			return "", err
		}
		if err := UpdateConnection(config, conn.Id, updated); err != nil {
			return "", err
		}
		return password, nil
	})
	conn.Password = password
	return conn, err
}

func resolvePassword(conn models.Connection, envPath string, prompt func(string, string) (string, error)) (string, error) {
	if conn.Password != "" {
		return conn.Password, nil
	}

	name := conn.PasswordEnv
	if name == "" {
		if conn.LegacyPassword != "" {
			return conn.LegacyPassword, nil
		}
		name = models.DefaultPasswordEnv(conn.Name, conn.Id)
	}
	if err := models.ValidatePasswordEnv(name); err != nil {
		return "", fmt.Errorf("invalid password_env for %q: %w", conn.Name, err)
	}

	password := os.Getenv(name)
	if password == "" {
		values, err := godotenv.Read(envPath)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			// Parsing errors can contain the contents of the secret file.
			return "", fmt.Errorf("cannot read or parse .env for %s", name)
		}
		password = values[name]
	}
	if password != "" {
		return password, nil
	}

	return prompt(conn.Name, name)
}

func promptForPassword(connectionName, envName string) (string, bool, error) {
	if !term.IsTerminal(os.Stdin.Fd()) || !term.IsTerminal(os.Stdout.Fd()) {
		return "", false, fmt.Errorf("password for %q is missing; set %s or run in an interactive terminal", connectionName, envName)
	}
	var password string
	var save bool
	form := huh.NewForm(huh.NewGroup(huh.NewInput().
		Title(fmt.Sprintf("Password for %s", connectionName)).
		Description("No password is available for this connection").
		EchoMode(huh.EchoModePassword).
		Value(&password).
		Validate(func(value string) error {
			if value == "" {
				return fmt.Errorf("enter a password")
			}
			return nil
		})), huh.NewGroup(huh.NewConfirm().
		Title("Save Password to .env?").
		Affirmative("Save").
		Negative("Use once").
		Value(&save)))
	if err := form.Run(); err != nil {
		return "", false, fmt.Errorf("read password for %q: %w", connectionName, err)
	}
	return password, save, nil
}
