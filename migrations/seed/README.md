# migrations/seed/

This directory is reserved for system seed data that Dexter needs in order to run and that is suited to being written as SQL.

The current schema doesn't rely on any built-in roles, default users or platform configuration, so there are no SQL files here yet.

## How it runs

`make init-sql` currently runs only the `*.sql` at the top level of `migrations/` and does not run this directory automatically.
When seed data is needed, run it explicitly after the schema has been initialized:

```bash
psql "$DATABASE_URL" -v ON_ERROR_STOP=1 -f migrations/seed/001_description.sql
```

If seed data is ever made part of the standard initialization flow, these must change together:

- `scripts/init_sql.py`
- the command descriptions in the root `Makefile`
- `README.md` and `migrations/README.md`

## What belongs here

Only data that meets all of the following goes here:

- Every environment needs it, and the application can't work properly without it.
- Its content doesn't depend on the deployment environment, real users or external service accounts.
- It can be rerun safely and idempotently.
- It contains no passwords, API secrets, private keys, tokens or other sensitive values.

Good examples are fixed permissions, stable enum mappings or system-level default configuration. What doesn't belong here:

- Sample users, test wallets and demo API keys.
- Data only for development environments.
- Data that can only be created with random IDs, password hashes or external API calls.
- Production data repairs or one-off backfills; those scripts go in `migrations/upgrades/`.

## File conventions

- File names use `NNN_description.sql`.
- Scripts stay idempotent with `ON CONFLICT DO NOTHING`, `ON CONFLICT ... DO UPDATE` or an equivalent.
- Use fixed IDs only when the application protocol explicitly depends on them, and explain why in the SQL header.
- SQL comments are in English, and state which schema files the data depends on and what happens when it is missing.
