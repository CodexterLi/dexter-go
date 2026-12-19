# deploy/redis/

A single-host deployment unit for self-hosted Redis, alongside `api/`, `worker/` and `traefik/`: its own compose file, started and stopped on its own, with its own data volume. For setups that don't use a managed cache such as ElastiCache and run Redis in Docker directly on the application server.

## Files

| File | Purpose |
| --- | --- |
| `docker-compose.yaml` | The `redis:7-alpine` container, named volume `dexter-redis-data`, ACL user injection, health check, loopback-only port mapping |
| `redis.conf` | Persistence (RDB + AOF), memory policy, network parameters; contains no secrets |
| `.env.example` | Template for the secrets; written by hand as `.env` on the server and read when compose starts |

## First deployment

1. Make sure `dexter-network` exists (start `deploy/traefik` first, or run `docker network create dexter-network` by hand).
2. Write `.env` by hand under `/srv/dexter-go/redis/` on the server (the deployment rsync excludes `.env.example`, so it never reaches the server):

   ```dotenv
   REDIS_USER=admin
   REDIS_PASSWORD=<strong-password>
   REDIS_PORT=6379
   ```

   Write any `$` in the password as `$$` (compose interpolates variables).
3. Start it and wait for the health check to pass:

   ```bash
   cd /srv/dexter-go/redis && docker compose up -d --wait
   ```

4. Point `deploy/api/config.yaml` at the container (on the same network, by service name), then release `api` the usual way:

   ```yaml
   redis:
     host: "redis"
     port: 6379
     username: "admin"
     password: "<same as in .env>"
   ```

## Authentication model

- Uses Redis 6+ ACLs: the built-in `default` user is disabled, and `REDIS_USER` has access to all keys, channels and commands; it corresponds to `redis.username` / `redis.password` in the api configuration.
- The user and password are injected as `--user ...` directives through the compose `command`; the secrets live only in `.env`, so `redis.conf` is safe to commit to the repository.
- The health check runs `redis-cli --user $REDIS_USER ping`, with the password taken from the container environment variable `REDISCLI_AUTH`, so it never appears on the command line.

## Access

| From | Address | Notes |
| --- | --- | --- |
| `api` / `worker` containers | `redis:6379` | Both on `dexter-network`, using the compose service name |
| The server itself | `127.0.0.1:6379` | The port binds only to the loopback address and is not exposed to the internet |
| Development machine | SSH tunnel | `ssh -L 6379:127.0.0.1:6379 ec2-user@<host>` |

Interactive access inside the container (the password is taken from `REDISCLI_AUTH` automatically):

```bash
docker exec -it dexter-redis redis-cli --user admin
```

## Persistence and memory

- `redis.conf` turns on both RDB snapshots and AOF (`appendfsync everysec`), so unconsumed messages in Redis Streams survive a restart.
- `maxmemory-policy noeviction`, with no `maxmemory` set by default: Streams and cache keys must not be evicted silently. When memory needs a limit, assess the machine's size and set up monitoring first, then turn on `maxmemory` in `redis.conf`.

## Day-to-day operations

```bash
docker compose logs -f                                                 # view logs
docker exec dexter-redis redis-cli --user admin INFO persistence        # view persistence status
docker exec dexter-redis redis-cli --user admin BGSAVE                  # trigger a snapshot by hand
docker run --rm -v dexter-redis-data:/data -v "$PWD":/backup alpine \
  tar czf /backup/redis-data.tgz -C /data .                             # back up the data volume
```

- After changing `redis.conf`: `docker compose up -d --force-recreate` (the config is mounted read-only, so `CONFIG REWRITE` is unavailable; this is expected).
- Rotating the password: change `.env`, run `docker compose up -d` to recreate the container, then update `deploy/api/config.yaml` to match.

## Relation to CI

- `.github/workflows/deploy.yml` only rsyncs `deploy/` to the server (excluding `.env`, `.env.example` and `README.md`); it never starts or restarts the containers in this directory. Changes to `redis.conf` are synced, but only take effect after a manual `up -d --force-recreate`.
- The data lives in the named volume `dexter-redis-data`, not in this directory, so rsync `--delete` doesn't affect it.
