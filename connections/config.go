package connections

import (
	"blueprint/appinfo"
	"blueprint/models"

	"encoding/json"
	"os"
)

// Load connections from config.json file
func LoadConnections() (*models.ConnectionsFile, error) {

	var config models.ConnectionsFile

	if _, err := os.Stat(appinfo.ConnectionsFile); os.IsNotExist(err) {
		if err := SaveConnections(&config); err != nil {
			return nil, err
		}
	}

	data, err := os.ReadFile(appinfo.ConnectionsFile)
	if err != nil {
		return nil, err
	}

	err = json.Unmarshal(data, &config)
	if err != nil {
		return nil, err
	}

	return &config, nil
}
