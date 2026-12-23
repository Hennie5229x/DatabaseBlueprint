package connections

import (
	"blueprint/models"
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/joho/godotenv"
)

// StorePassword prepares the reference and persists a supplied password before
// the caller saves the connection. A blank password leaves the file alone.
func StorePassword(conn *models.Connection, password string) error {
	const path = ".env"
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read .env: %w", err)
	}
	name := conn.PasswordEnv
	if name == "" {
		name = models.DefaultPasswordEnv(conn.Name, conn.Id)
	}
	if err := models.ValidatePasswordEnv(name); err != nil {
		return fmt.Errorf("invalid password_env for %q: %w", conn.Name, err)
	}
	if password != "" {
		data, err = setDotenvPassword(data, name, password)
		if err != nil {
			return err
		}
		if err := writePrivateFile(path, data); err != nil {
			return fmt.Errorf("save .env: %w", err)
		}
	}
	conn.PasswordEnv = name
	return nil
}

func setDotenvPassword(data []byte, name, password string) ([]byte, error) {
	// Replace the assignment written by Blue while preserving the web app's
	// comments, quoting, ordering and unrelated variables.
	startMarker := []byte("# Blue password for " + name + "\n")
	endMarker := []byte("# End Blue password for " + name + "\n")
	prefix, suffix := data, []byte(nil)
	if start := bytes.LastIndex(data, startMarker); start != -1 &&
		(start == 0 || data[start-1] == '\n') {
		if end := bytes.Index(data[start+len(startMarker):], endMarker); end != -1 {
			prefix = data[:start]
			suffix = data[start+len(startMarker)+end+len(endMarker):]
		}
	}
	encoded, err := godotenv.Marshal(map[string]string{name: password})
	if err != nil {
		return nil, fmt.Errorf("encode password for .env")
	}
	assignments := []string{encoded}
	if !strings.ContainsAny(password, "'\r\n") {
		assignments = append([]string{name + "='" + password + "'"}, assignments...)
	}

	previous, err := godotenv.UnmarshalBytes(data)
	if err != nil {
		return nil, fmt.Errorf("cannot parse .env")
	}

	for _, assignment := range assignments {
		// Validate the assignment alone before combining it with existing text.
		pair, err := godotenv.Unmarshal(assignment)
		if err != nil || len(pair) != 1 || pair[name] != password {
			continue
		}
		out := append([]byte(nil), prefix...)
		out = append(out, suffix...)
		if len(out) > 0 && out[len(out)-1] != '\n' {
			out = append(out, '\n')
		}
		out = append(out, startMarker...)
		out = append(out, assignment...)
		out = append(out, '\n')
		out = append(out, endMarker...)
		parsed, err := godotenv.UnmarshalBytes(out)
		if err != nil || parsed[name] != password {
			continue
		}
		unchanged := true
		for key, value := range previous {
			if current, ok := parsed[key]; key != name && (!ok || current != value) {
				unchanged = false
				break
			}
		}
		if unchanged {
			return out, nil
		}
	}
	return nil, fmt.Errorf("cannot store this password in .env without changing its value")
}
