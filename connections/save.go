package connections

import (
	"blueprint/appinfo"
	"blueprint/models"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// Write to JSON file
func SaveConnections(config *models.ConnectionsFile) error {
	data, err := json.MarshalIndent(config, "", "    ")
	if err != nil {
		return err
	}

	return writePrivateFile(appinfo.ConnectionsFile, data)
}

func writePrivateFile(path string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".blue-tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err := file.Write(data); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func UpdateConnection(config *models.ConnectionsFile, id string, updated models.Connection) error {
	for i := range config.Connections {
		if config.Connections[i].Id == id {
			updated.Id = id
			if updated.PasswordEnv != "" {
				updated.LegacyPassword = ""
			}
			config.Connections[i] = updated
			return SaveConnections(config)
		}
	}

	return fmt.Errorf("connection with id %q not found", id)
}
