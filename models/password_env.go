package models

import (
	"fmt"
	"regexp"
	"strings"
)

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
var invalidEnvNamePart = regexp.MustCompile(`[^A-Za-z0-9_]+`)

func DefaultPasswordEnv(connectionName, connectionID string) string {
	name := invalidEnvNamePart.ReplaceAllString(connectionName, "_")
	id := strings.ReplaceAll(connectionID, "-", "")
	return strings.ToUpper("BLUE_" + name + "_" + id)
}

// ValidatePasswordEnv accepts an empty value so the caller can supply a default.
func ValidatePasswordEnv(name string) error {
	if name != "" && !envName.MatchString(name) {
		return fmt.Errorf("expected a valid environment variable name")
	}
	return nil
}
