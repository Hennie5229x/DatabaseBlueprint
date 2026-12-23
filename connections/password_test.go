package connections

import (
	"blueprint/models"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolvePassword(t *testing.T) {
	const key = "BLUE_TEST_7405E4AC1762465FBAD954CC940F9EEA"
	dotenv := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(dotenv, []byte(key+"='file $# password'\n"), 0600); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name       string
		conn       models.Connection
		env        *string
		missing    bool
		want       string
		wantPrompt bool
	}{
		{name: "flag override", conn: models.Connection{PasswordEnv: key, Password: "override"}, env: new("shell"), want: "override"},
		{name: "shell overrides dotenv", conn: models.Connection{PasswordEnv: key}, env: new("shell"), want: "shell"},
		{name: "optional dotenv", conn: models.Connection{PasswordEnv: key}, want: "file $# password"},
		{name: "blank shell falls back to dotenv", conn: models.Connection{PasswordEnv: key}, env: new(""), want: "file $# password"},
		{name: "blank with no dotenv prompts", conn: models.Connection{PasswordEnv: key}, env: new(""), missing: true, want: "entered", wantPrompt: true},
		{name: "no dotenv prompts", conn: models.Connection{PasswordEnv: key}, missing: true, want: "entered", wantPrompt: true},
		{name: "legacy connection", conn: models.Connection{LegacyPassword: "previous"}, want: "previous"},
		{name: "reference ignores legacy", conn: models.Connection{PasswordEnv: key, LegacyPassword: "previous"}, missing: true, want: "entered", wantPrompt: true},
		{name: "default variable", conn: models.Connection{Name: "test", Id: "7405e4ac-1762-465f-bad9-54cc940f9eea"}, want: "file $# password"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(key, "")
			if tc.env == nil {
				if err := os.Unsetenv(key); err != nil {
					t.Fatal(err)
				}
			} else {
				t.Setenv(key, *tc.env)
			}
			path := dotenv
			if tc.missing {
				path += ".missing"
			}
			prompted := false
			got, err := resolvePassword(tc.conn, path, func(_ string, name string) (string, error) {
				prompted = true
				if name != key {
					t.Errorf("unexpected environment variable %s", name)
				}
				return "entered", nil
			})
			if err != nil || got != tc.want || prompted != tc.wantPrompt {
				t.Fatalf("unexpected credential resolution: matched=%v prompted=%v error=%v", got == tc.want, prompted, err)
			}
		})
	}
}

func TestStorePassword(t *testing.T) {
	t.Chdir(t.TempDir())
	const existing = "# app settings\nAPP_MODE=dev\n"
	if err := os.WriteFile(".env", []byte(existing), 0600); err != nil {
		t.Fatal(err)
	}
	config := &models.ConnectionsFile{}
	conn := models.Connection{Id: "7405e4ac-1762-465f-bad9-54cc940f9eea", Name: "webapp-dev"}
	password := " 007 #' \" $TEST \\ ! ` "
	if err := StorePassword(&conn, password); err != nil {
		t.Fatal(err)
	}
	if conn.PasswordEnv != "BLUE_WEBAPP_DEV_7405E4AC1762465FBAD954CC940F9EEA" {
		t.Fatalf("unexpected reference %q", conn.PasswordEnv)
	}
	config.Connections = append(config.Connections, conn)
	if err := SaveConnections(config); err != nil {
		t.Fatal(err)
	}
	got, err := resolvePassword(conn, ".env", nil)
	if err != nil || got != password {
		t.Fatal("the saved password did not round-trip")
	}

	other := models.Connection{Id: "04d319d1-29bc-4cfa-bb36-9d76a89d3eed", Name: "webapp_dev"}
	if err := StorePassword(&other, "other-password"); err != nil {
		t.Fatal(err)
	}
	if other.PasswordEnv == conn.PasswordEnv {
		t.Fatal("normalized connection names collided")
	}

	ref := conn.PasswordEnv
	conn.Name = "renamed"
	if err := StorePassword(&conn, "00042"); err != nil {
		t.Fatal(err)
	}
	if conn.PasswordEnv != ref {
		t.Fatal("renaming changed the password reference")
	}
	got, err = resolvePassword(conn, ".env", nil)
	if err != nil || got != "00042" {
		t.Fatal("the updated password did not round-trip")
	}
	data, err := os.ReadFile(".env")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(data), existing) || strings.Count(string(data), conn.PasswordEnv+"=") != 1 {
		t.Fatal("dotenv settings were changed or the old password was retained")
	}
}
