package crud

import (
	"blueprint/connections"
	"blueprint/models"
	"fmt"
	"strings"

	"github.com/charmbracelet/huh"
)

func Edit(input models.CommandInput) {

	var Argument string = ""
	if len(input.Arguments) > 0 {
		Argument = input.Arguments[0]
	}

	id, conn := connections.GetConnection(Argument)

	if id == "" || conn == nil {
		//fmt.Println("❌ Failed to connect!")
		return
	}

	options := make([]huh.Option[models.DatabaseType], 0, len(models.DatabaseTypes))

	for _, db := range models.DatabaseTypes {
		options = append(options,
			huh.NewOption(db.Name, db.Value),
		)
	}

	var (
		name     string = conn.Name
		server   string = conn.Server
		port     string = conn.Port
		database string = conn.Database
		username string = conn.User
		password string
		dbType   models.DatabaseType = conn.Type
	)

	// Input Form
	form := huh.NewForm(
		huh.NewGroup(

			huh.NewInput().
				Title("Connection Name").
				Value(&name),

			huh.NewSelect[models.DatabaseType]().
				Title("Database Type").
				Options(options...).
				Value(&dbType),

			huh.NewInput().
				Title("Server").
				Value(&server),

			huh.NewInput().
				Title("Port").
				Value(&port),

			huh.NewInput().
				Title("Database").
				Value(&database),

			huh.NewInput().
				Title("Username").
				Value(&username),

			huh.NewInput().
				Title("Database password").
				Description("Blue saves the password in .env. Leave blank to keep the current password.").
				EchoMode(huh.EchoModePassword).
				Value(&password),
		),
	)

	if err := form.Run(); err != nil {
		return
	}

	config, err := connections.LoadConnections()
	if err != nil {
		panic(err)
	}

	updated := models.Connection{
		Type:        dbType,
		Name:        name,
		Server:      server,
		Port:        port,
		Database:    database,
		User:        username,
		Id:          id,
		PasswordEnv: conn.PasswordEnv,
	}

	if !strings.EqualFold(name, conn.Name) && NameExist(name, *config) {
		fmt.Printf("Connection name %q already exists\n", name)
		return
	}
	if password == "" {
		password = conn.LegacyPassword
	}
	if err := connections.StorePassword(&updated, password); err != nil {
		fmt.Println(err)
		return
	}

	if err := connections.UpdateConnection(config, id, updated); err != nil {
		fmt.Println(err)
		return
	}

	fmt.Println("✅ Connection updated!")
}
