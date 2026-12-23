package models

type ConnectionsFile struct {
	Connections []Connection `json:"connections"`
}

type Connection struct {
	Id             string       `json:"id"`
	Type           DatabaseType `json:"type"`
	Name           string       `json:"name"`
	Server         string       `json:"server"`
	Port           string       `json:"port"`
	Database       string       `json:"database"`
	User           string       `json:"user"`
	PasswordEnv    string       `json:"password_env,omitempty"`
	LegacyPassword string       `json:"password,omitempty"` // Retained until an existing connection is edited.
	Password       string       `json:"-"`                  // Runtime credential or command-line override.
}
