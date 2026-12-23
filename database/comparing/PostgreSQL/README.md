# PostgreSQL migration MVP

The source connection holds the desired schema. The generated script changes the
target database to match the supported parts of the source schema. Both
connections are read in read-only, repeatable-read transactions. The command
never applies the script.

## Generate a script

```bash
blue compare ServSyncDesired ServSyncBaseline
```

The script is written to `Migrations/ServSyncDesired-to-ServSyncBaseline.sql`.
Running compare again replaces that file. The confirmation displays both
connections and the target database to be migrated.

Review the file before running it on a disposable copy of the target. A script
checks the target database name, uses a transaction and sets a local search path.
The name check cannot distinguish servers with databases of the same name.

## Supported changes

- Add ordinary columns to existing, non-inherited tables.
- Change or remove column defaults.
- Allow NULL on an existing column.
- Update column comments.
- Drop ordinary columns with the explicit option below.

```bash
blue compare ServSyncDesired ServSyncBaseline --allow-drop-columns
```

Dropping a column permanently removes its data. Renames are not inferred and
may appear as an addition and a drop. Back up the target and review the SQL
before opting in. The script locks the affected table and checks for dependent
objects before a drop. Identity and generated columns remain blocked.

Adding a column with a default can populate existing rows and may rewrite the
table. A volatile default can call functions or advance sequences, even if
the transaction later fails. DDL can take locks. Changing a default affects
future inserts and does not update existing rows.

## Review and limitations

A new NOT NULL column without a default, tightening nullability, type changes,
column reordering, table creation or removal, and changes to constraints,
indexes, sequences, types, routines, views, triggers, policies, rules,
extensions or schemas require manual review. Changes to partitioned, inherited,
foreign and view relations are also blocked. The catalog comparison covers the
listed objects and selected properties. Roles, privileges, server configuration,
foreign server settings, publications, subscriptions and other objects outside
this scope are not fully compared.

If review is required, the command writes a blocked script and exits with an
error. The script raises an exception before any migration DDL and comments out
proposed changes. Resolve the review items manually, then compare again. The
option for column drops does not override other blockers.

The MVP does not synchronize table data or sequence values and does not
automatically check the full schema for drift at execution time. Generate
again if either schema has changed. Always review and test the script against
a fresh target copy before deployment. A connection or catalog error can leave
an older file at the output path, so check the command result and file timestamp.

## Tests

`go test ./...` runs the unit tests. For the integration suite, set
`BLUEPRINT_MIGRATION_TEST_DSN` to a **disposable** PostgreSQL server with
permission to create databases, then run

```bash
go test -count=1 -v ./database/comparing/PostgreSQL
```

The integration suite creates and drops uniquely named test databases.

Validation on PostgreSQL 18.6 included two disposable ServSync copies,
column backfill and removal, data preservation, blocked type and NOT NULL
changes, dependency checks, wrong-database protection and transaction rollback.
