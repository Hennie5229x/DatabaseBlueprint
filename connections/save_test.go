package connections

import (
	"blueprint/appinfo"
	"blueprint/models"
	"os"
	"strings"
	"testing"
)

func TestEditMigratesLegacyConnection(t *testing.T) {
	t.Chdir(t.TempDir())
	input := `{"connections":[{"id":"existing","name":"webapp-dev","database":"webapp","password":"old-secret"}]}`
	if err := os.WriteFile(appinfo.ConnectionsFile, []byte(input), 0600); err != nil {
		t.Fatal(err)
	}
	config, err := LoadConnections()
	if err != nil {
		t.Fatal(err)
	}
	updated := config.Connections[0]
	if updated.LegacyPassword != "old-secret" {
		t.Fatal("existing password could not be read")
	}
	updated.Password = "runtime-secret"
	updated.PasswordEnv = models.DefaultPasswordEnv(updated.Name, updated.Id)
	if err := UpdateConnection(config, updated.Id, updated); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(appinfo.ConnectionsFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(saved), "-secret") || strings.Contains(string(saved), `"password"`) {
		t.Fatal("saved config contains a plaintext password field or value")
	}
	config, err = LoadConnections()
	if err != nil {
		t.Fatal(err)
	}
	conn := config.Connections[0]
	if conn.Id != "existing" || conn.Database != "webapp" || conn.PasswordEnv != "BLUE_WEBAPP_DEV_EXISTING" {
		t.Fatal("migration did not preserve the connection or write its variable name")
	}
}
