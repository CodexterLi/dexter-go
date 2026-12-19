# deploy/postgres/

A single-host deployment unit for self-hosted PostgreSQL, alongside `api/`, `worker/` and `traefik/`: its own compose file, started and stopped on its own, with its own data volume. For setups that don't use a managed database such as RDS and run the database in Docker directly on the application server.

## Files

| File | Purpose |
| --- | --- |
| `docker-compose.yaml` | The `postgres:latest` container, named volume `dexter-postgres-data`, health check, loopback-only port mapping |
| `.env.example` | Template for the secrets; written by hand as `.env` on the server and read when compose starts |
| `initdb/` | Mounted at `/docker-entrypoint-initdb.d`; its `*.sql` / `*.sh` run once in file-name order, only when the data volume is empty |

## First deployment

1. Make sure `dexter-network` exists (start `deploy/traefik` first, or run `docker network create dexter-network` by hand).
2. Write `.env` by hand under `/srv/dexter-go/postgres/` on the server (the deployment rsync excludes `.env.example`, so it never reaches the server):

   ```dotenv
   POSTGRES_USER=postgres
   POSTGRES_PASSWORD=<strong-password>
   POSTGRES_DB=dexter_db
   POSTGRES_PORT=5432
   ```

   Write any `$` in the password as `$$` (compose interpolates variables).
3. Optional: copy `migrations/*.sql` into `initdb/` to create the tables automatically on first start; or initialize after starting (see the next section).
4. Start it and wait for the health check to pass:

   ```bash
   cd /srv/dexter-go/postgres && docker compose up -d --wait
   ```

5. Point `deploy/api/config.yaml` at the container (on the same network, by service name), then release `api` the usual way:

   ```yaml
   database:
     host: "postgres"
     port: 5432
     user: "postgres"
     password: "<same as in .env>"
     dbname: "dexter_db"
     require_auth: "scram-sha-256"
   ```

## Initializing the schema

`initdb/` runs only once, when the data volume is empty; files added to it later never run. Initialize a database that is already running in either of these ways:

```bash
# On the server, through the container (no local psql needed)
for f in migrations/[0-9]*.sql; do
  docker exec -i dexter-postgres psql -U postgres -d dexter_db -v ON_ERROR_STOP=1 < "$f"
done
```

```bash
# From your machine, through an SSH tunnel + make init-sql
ssh -L 5432:127.0.0.1:5432 ec2-user@<host>
DATABASE_URL="postgres://postgres:<password>@localhost:5432/dexter_db?sslmode=disable" make init-sql
```

`migrations/` has one file per table, run in numeric order, and each file can be rerun; schema changes to deployed databases go through `migrations/upgrades/`, see `migrations/README.md`.

## Access

| From | Address | Notes |
| --- | --- | --- |
| `api` / `worker` containers | `postgres:5432` | Both on `dexter-network`, using the compose service name |
| The server itself | `127.0.0.1:5432` | The port binds only to the loopback address and is not exposed to the internet |
| Development machine | SSH tunnel | `ssh -L 5432:127.0.0.1:5432 ec2-user@<host>` |

Inside the container, `docker exec dexter-postgres psql -U postgres` goes through the Unix socket, and the image trusts local connections by default (`trust`), so no password is needed; connections from the network always use `scram-sha-256`.

## Day-to-day operations

```bash
docker compose logs -f                                                   # view logs
docker exec dexter-postgres pg_dump -U postgres -Fc dexter_db > dexter_db.dump   # logical backup
docker exec -i dexter-postgres pg_restore -U postgres -d dexter_db --clean --if-exists < dexter_db.dump  # restore
```

To tune parameters for the machine's size, uncomment the `command:` block in the compose file and override server parameters with `-c key=value`; they take effect after `docker compose up -d`, with no re-initialization needed.

## Versions and upgrades

- The image is `postgres:latest` (currently 18.x). PostgreSQL data directories are not compatible across major versions: once `docker compose pull` fetches a new major version, the container fails to start because the data directory version doesn't match. **Back up before a major upgrade**, then migrate with `pg_dump`/`pg_restore` or `pg_upgrade`; for a minor upgrade (e.g. 18.6 → 18.7), just `pull` + `up -d`.
- 18+ images put `PGDATA` in `/var/lib/postgresql/<major>/docker`, so compose mounts the volume on the parent directory `/var/lib/postgresql`, which is also the layout the official image reserves for `pg_upgrade`. Don't change it back to `/var/lib/postgresql/data`, or the data lands in an anonymous volume and is lost when the container is recreated.
- `POSTGRES_INITDB_ARGS=--data-checksums` only takes effect on the first initialization.

## Relation to CI

- `.github/workflows/deploy.yml` only rsyncs `deploy/` to the server (excluding `.env`, `.env.example` and `README.md`); it never starts or restarts the containers in this directory, and all starting, stopping and upgrading is done by hand.
- The data lives in the named volume `dexter-postgres-data`, not in this directory, so rsync `--delete` doesn't affect it. Files put into `initdb/` by hand are deleted at the next sync, but `initdb/` only runs on the first initialization anyway, so this has no real effect.
