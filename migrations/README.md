# migrations/

This directory holds Dexter's PostgreSQL schema: the source for initializing an empty database and the schema sqlc generates from.

## What goes where

| Path | Purpose | Run automatically |
| --- | --- | --- |
| `NNN_description.sql` | Numbered schema SQL, read when initializing an empty database and by sqlc | `make init-sql` |
| `seed/` | Optional system seed data | No |
| `upgrades/` | One-off upgrade, backfill or repair scripts for deployed databases | No |

`scripts/init_sql.py` reads only the `*.sql` at the top level of `migrations/`; it does not recurse into `seed/` or
`upgrades/`. `sqlc.yaml` likewise reads only the top-level SQL.

## Current schema

One table per file (with its indexes, triggers and comments), run in numeric order:

| File | Objects | Description |
| --- | --- | --- |
| `001_init.sql` | `users`, `update_updated_at_column()` | Wallet users, and the trigger function that maintains update times |
| `002_passkeys.sql` | `passkeys` | Passkeys registered by users (WebAuthn credentials) |
| `003_api_keys.sql` | `api_keys` | API keys created by users (credentials for programmatic access) |

Main relations:

```text
users
  ├── passkeys.user_id  (ON DELETE CASCADE)
  └── api_keys.user_id  (ON DELETE CASCADE)
```

- Every primary key is a UUIDv7 generated in the application (`UUID` type).
- `users.wallet_address` uniquely identifies a wallet user.
- `passkeys.credential_id` is the WebAuthn credential ID (unique; sign-in looks credentials up by it); `passkeys.credential` is the credential record (public key, signature counter, flags) as JSON,
  read and written whole by the application and never parsed by the database.
- `api_keys.key` is the key identifier, safe to send in the open; the API secret is stored only as a bcrypt hash,
  `secret_hash`, and never in plain text.
- Deleting a user cascades to their passkeys and API keys.

## Initializing an empty database

`make init-sql` runs the top-level SQL in lexicographic file-name order and sets
`ON_ERROR_STOP=1` for `psql`. It needs the PostgreSQL client installed locally.

Prefer a connection string:

```bash
DATABASE_URL="postgres://postgres:password@localhost:5432/dexter_db?sslmode=disable" make init-sql
```

Separate environment variables work too:

```bash
DB_HOST=localhost \
DB_PORT=5432 \
DB_USER=postgres \
DB_PASSWORD=password \
DB_NAME=dexter_db \
make init-sql
```

To only see the commands that would run:

```bash
python3 scripts/init_sql.py --dry-run
```

Each file carries its own `BEGIN; ... COMMIT;` and can be rerun (`IF NOT EXISTS`, `CREATE OR REPLACE`),
so running `make init-sql` against the same database again is safe. It is not a migration tool with version tracking, though:
schema changes and data backfills for deployed databases go through `upgrades/`.

## Changing the schema

When adding or changing database structure:

1. Add the next `NNN_description.sql`: a three-digit zero-padded number, and a description in English snake_case.
   **One table per file**: a new table, with its indexes, triggers and comments, gets a file of its own; don't append it to `001_init.sql` or another table's file.
2. Wrap the whole file in `BEGIN; ... COMMIT;` and write statements that can be rerun (`CREATE TABLE IF NOT EXISTS`,
   `CREATE INDEX IF NOT EXISTS`, `CREATE OR REPLACE TRIGGER`), so a run that stops halfway doesn't leave an incomplete structure.
3. Add English `COMMENT ON TABLE` / `COMMENT ON COLUMN` for the table and for columns that aren't obvious.
4. Update the queries under `services/api/internal/infrastructure/persistence/sqlc/queries/` to match.
5. Run `make sqlc`, then `make fmt`, `make lint` and `make test`.
6. If the database is already deployed, prepare a separate `upgrades/` script and run it by hand as part of the release process.

Don't change only the sqlc-generated files; `queries/*.sql` and the schema SQL in this directory are the generator's input.

## SQL conventions

- SQL comments and database object comments are in English, like everything outside `docs/`.
- Table, column and index names use `snake_case`.
- Primary keys default to UUIDv7 generated in the application (`UUID` type, `uuid.NewV7()` from the standard library).
- Time columns use `TIMESTAMPTZ`; creation times default to `NOW()`.
- Foreign keys must choose their delete behavior explicitly: `CASCADE`, `RESTRICT` or `SET NULL`.
- Leave uniqueness and business constraints to PostgreSQL where possible, rather than relying only on validation in the application.
- Passwords, API secrets, private keys and tokens must never enter the schema, seed or upgrade scripts in plain text.
- Don't write environment addresses, real accounts or business test data into the schema SQL.

## Existing databases

This repository has no migration version table yet, and nothing tracks "which scripts have run" automatically. For a database already deployed:

- Don't rerun all of `migrations/*.sql`.
- Back up first, and verify the upgrade script on a copy of the database.
- Run only the `upgrades/YYYYMMDD_description.sql` that belongs to this release.
- When the application depends on new columns or constraints, upgrade the database first and release the application after, by default.

Details are in [upgrades/README.md](upgrades/README.md).
