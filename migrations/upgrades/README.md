# migrations/upgrades/

This directory holds one-off upgrade scripts for Dexter's deployed PostgreSQL databases, such as backfilling existing data, switching constraints,
pre-checks before a dangerous change, or data repairs that can't run when an empty database is initialized.

Register each new script here:

| Script | Purpose |
| --- | --- |
| `20261124_add_passkeys.sql` | Adds the `passkeys` table to databases initialized before passkey sign-in shipped (same content as `002_passkeys.sql`; can be rerun) |

## Boundary with the top-level migrations

- `migrations/NNN_description.sql` describes the schema changes a new database runs in order, and is also sqlc's
  schema input.
- `migrations/upgrades/YYYYMMDD_description.sql` only serves data that already exists, and is never read by
  `make init-sql` or `make sqlc`.
- When the schema changes, an upgrade alone is not enough; the top-level migrations must still bring an empty database to
  the structure the current code needs.

## Naming

Use `YYYYMMDD_description.sql`, for example:

```text
20260812_add_user_role.sql
```

When there are several scripts on the same day, add a two-digit sequence number after the date:

```text
20260812_01_add_user_role.sql
20260812_02_backfill_user_role.sql
```

## Script requirements

- SQL comments are in English, and the header states the purpose of the change, its preconditions and the release it belongs to.
- Use `BEGIN; ... COMMIT;` by default; PostgreSQL operations that can't run inside a transaction must be called out explicitly.
- Keep scripts idempotent where possible, e.g. with `IF EXISTS`, `IF NOT EXISTS` or a conditional `UPDATE`.
- Before a destructive change, check the existing data first; when it can't be judged safely and automatically, `RAISE EXCEPTION` to stop the migration.
- Backfilling a large table needs an assessment of locks, WAL, batch size and run time; don't copy it straight into production and run it.
- Don't record database passwords, connection strings, host IPs, real user information or other environment-sensitive data.
- Every script needs a clear validation query and a rollback plan; when it is irreversible, say so plainly.

Recommended script header:

```sql
-- Purpose: Add the users.role column required by release vX.Y.Z.
-- Preconditions: users exists and no application instance writes the new role yet.
-- Rollback: Drop users.role only before the new application version is deployed.
-- Validation: SELECT role, COUNT(*) FROM users GROUP BY role;
```

## Release process

1. Update the top-level schema SQL, the sqlc queries and the generated code.
2. Write the upgrade script, and verify it on a copy of production data or on a staging database.
3. Take a backup, and confirm the table locking and the rollback plan.
4. If the new code depends on the new structure, upgrade the database first, then release the application.
5. Run the validation queries, and confirm that the application logs and key endpoints look healthy.
6. Record the environment and the result in the release record or the migration management system; don't put sensitive environment details in the repository's docs.

To run a script by hand:

```bash
psql "$DATABASE_URL" -v ON_ERROR_STOP=1 \
  -f migrations/upgrades/20260812_add_user_role.sql
```

This repository doesn't integrate an automatic migration-tracking tool yet, so operations must keep a clear record of which upgrade scripts have run in each environment.
