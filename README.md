# Database Blueprint

Database Blueprint exports database structure and data into readable `.sql`
files that can be committed to Git and recreated later.

SQL Server and PostgreSQL are supported. MySQL and SQLite are planned.

## Install and Update (Linux and macOS)

```bash
curl -fsSL \
  https://raw.githubusercontent.com/Hennie5229x/DatabaseBlueprint/refs/heads/main/install.sh |
  sh
```

Verify:

```bash
blue
```

The installer supports Linux `amd64` and macOS `arm64` (Apple Silicon). It
installs `blue` to `~/.local/bin`. If that directory is not already in your
`PATH`, add it to `~/.bashrc` or `~/.zshrc`:

```bash
export PATH="$HOME/.local/bin:$PATH"
```

On macOS, Gatekeeper may block the unsigned binary. If that happens, run the
`xattr` command printed by the installer.

## Windows and Intel macOS

Windows users can install the CLI from PowerShell. This installs the current
user's copy without requiring Administrator access:

```powershell
irm https://raw.githubusercontent.com/Hennie5229x/DatabaseBlueprint/main/install.ps1 | iex
```

Restart PowerShell or Command Prompt after installation, then verify:

```powershell
blue
```

The Windows installer supports `amd64` PCs. Intel macOS users must download or
build the executable manually.

Download or build the executable, then run it directly:

Windows:

```powershell
.\blue.exe
```

macOS/Linux:

```bash
./blue
```

## Getting Started

Create a connection:

```bash
blue add
```

View saved connections:

```bash
blue list
```

Test a connection:

```bash
blue test <connection-name>
```

Export the database:

```bash
blue script <connection-name>
```

This creates a folder named after the connection containing the database
scripts, data, and `RunOrder.json`. The folder can be committed to Git.

Recreate the database from the exported scripts:

```bash
blue create <connection-name>
```

The `create` command asks for confirmation before creating or overwriting the
target database.

## PostgreSQL schema run order

PostgreSQL exports use catalog dependencies to order the scripts in
`RunOrder.json`. Run the `pre_data` scripts in order, load the table data,
then run the `post_data` scripts in order and restore sequence states. The
`create` command handles these steps automatically. Older exports without
phases remain readable.

Column defaults and table constraints are scripted separately from tables.
Indexes and foreign keys are applied after data, followed by any dependent
operations in the order recorded in the manifest. Triggers are created after
data loading, and populated materialized views are refreshed after their
prerequisites. Refreshing recomputes their contents from the restored data.

The planner reports cycles and dependencies on unsupported user objects
instead of emitting an unsafe order. PostgreSQL does not record every
dependency in string-bodied functions or dynamic SQL. Function body checking
is disabled during schema restoration, so review runtime dependencies separately.
Objects outside the exporter's supported schema scope are not automatically
scripted.

To run the disposable PostgreSQL regression test, set
`BLUEPRINT_TEST_POSTGRES_RUNORDER_DSN` to a test server connection with
permission to create and drop databases, then run
`go test ./database/creating -run TestPostgreSQLRunOrderRestore -count=1`.
The test creates and removes uniquely named databases on that server.

## PostgreSQL migration scripts

Compare a desired source schema against the target database to migrate:

```bash
blue compare <desired-source> <current-target>
```

The command writes a reviewable script under `Migrations/` and never applies
it. Column drops require an explicit option. See the
[PostgreSQL migration MVP guide](database/comparing/PostgreSQL/README.md) for
supported changes, safety checks and testing instructions.

## Useful Commands

Edit a connection:

```bash
blue edit <connection-name>
```

Delete a connection:

```bash
blue delete <connection-name>
```

Script only the database schema:

```bash
blue script <connection-name> --schema-only
```

Script only the database data:

```bash
blue script <connection-name> --data-only
```

## Uninstall (Linux and macOS)

```bash
curl -fsSL \
  https://raw.githubusercontent.com/Hennie5229x/DatabaseBlueprint/refs/heads/main/uninstall.sh |
  sh
```

Windows PowerShell:

```powershell
irm https://raw.githubusercontent.com/Hennie5229x/DatabaseBlueprint/main/uninstall.ps1 | iex
```
