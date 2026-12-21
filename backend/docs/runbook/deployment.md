# Deployment Runbook

This runbook describes local and Docker Compose deployment for the Go backend.
Production deployments should add secret management, immutable images, backup
monitoring, and an orchestrator-specific rollout policy.

## Prerequisites

- Docker Desktop with Compose v2.
- Go compatible with `backend/go.mod` for local execution.
- Production secrets supplied externally. Do not use Compose fallback values for
	database, JWT, encryption, cursor-signing, or super-admin credentials.

## Docker Compose Startup

Run from `backend/deployments/docker/`. Pass the backend-level `.env`
explicitly; Compose otherwise looks for a file in the current directory:

```powershell
docker compose --env-file ../../.env config --quiet
docker compose --env-file ../../.env up -d --build
docker compose --env-file ../../.env ps -a
```

Startup order is:

```text
PostgreSQL/Redis healthy -> migrate successful -> seed successful -> API/worker
API healthy -> Nginx
```

Adminer and Asynqmon are opt-in development tools. From `backend/`, run
`make docker-up-dev` to include them. Adminer is at `http://localhost:8081`;
connect with PostgreSQL server `postgres`, database/user `pharmaciano`, and the
`DB_PASSWORD` from `.env`. Asynqmon is at `http://localhost:8082` and uses the
worker's Redis database 1. Do not expose these unauthenticated tools publicly.

The `migrate` service runs `cmd/migrate`; `seed` runs `cmd/seed`. API and worker
do not start when either one-shot service fails.

## Verification

```powershell
docker compose --env-file ../../.env ps
docker compose --env-file ../../.env logs --tail=100 migrate
docker compose --env-file ../../.env logs --tail=100 seed
docker compose --env-file ../../.env logs --tail=100 api
```

Expected API logs include `postgres pools ready`, `redis ready`, `http server
listening`, and `rbac enforcer snapshot loaded`.

```powershell
(Invoke-WebRequest -UseBasicParsing http://localhost:8080/livez).StatusCode
(Invoke-WebRequest -UseBasicParsing http://localhost:8080/readyz).StatusCode
(Invoke-WebRequest -UseBasicParsing http://localhost/healthz).StatusCode
```

All should return `200`.

## Local Go Execution

From `backend/`, start PostgreSQL and Redis, then run:

```powershell
go run ./cmd/migrate
go run ./cmd/seed
go run ./cmd/api
```

The API checks dependencies and warms RBAC at startup but intentionally does
not run migrations. Schema changes remain explicit and are not raced by API
replicas.

## Configuration

`internal/platform/config` loads base `config/config.yaml`, the environment
overlay such as `config/config.docker.yaml`, and environment variables. These
Compose commands explicitly load `backend/.env`; keep `CURSOR_SIGNING_KEY`
unique and stable across API instances.

The PostgreSQL image applies `POSTGRES_PASSWORD` only when initializing an
empty data directory. Changing `DB_PASSWORD` in `.env` does not rotate the
password stored in an existing `postgres-data` volume. If they get out of
sync, connect to PostgreSQL locally and use `\password pharmaciano` to set the
role password to the current `DB_PASSWORD`; do not delete the volume to fix an
authentication error unless its data is confirmed disposable.

Validate the rendered configuration without printing secrets:

```powershell
docker compose --env-file ../../.env config --quiet
```

## Update and Rollback

```powershell
docker compose --env-file ../../.env build api worker migrate seed
docker compose --env-file ../../.env up -d
```

Prefer rolling back the image while retaining a backward-compatible schema.
Do not automatically run down migrations during an application rollback.

For a dirty failed migration, inspect logs and database state, take a backup,
then force only the confirmed last good version:

```powershell
docker compose --env-file ../../.env logs migrate
docker compose --env-file ../../.env run --rm migrate ./migrate -force <last-known-good-version>
docker compose --env-file ../../.env run --rm migrate ./migrate -direction up
```

## Shutdown and Cleanup

Stop services while retaining volumes:

```powershell
docker compose --env-file ../../.env down
```

`docker compose --env-file ../../.env down -v` deletes named PostgreSQL, Redis,
and application data; use it only for disposable development data after
confirming a backup is not needed.

## Production Gaps

Before production use, add image signing, secret-manager integration, TLS
automation, resource limits, centralized logs, backup monitoring, restore
drills, and alerts for failed migrations, unhealthy dependencies, and readiness
failures.
