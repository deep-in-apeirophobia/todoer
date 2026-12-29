#!/usr/bin/env bash
# Runs the server for development on http://127.0.0.1:8099, signed in with one
# click and no Bluesky. Postgres runs in Docker and keeps its data.
# `npm run dev` in web/ serves the page with hot reload and proxies to it.
set -euo pipefail
cd "$(dirname "$0")/.."

pg_port="${PG_PORT:-47933}"
port="${PORT:-8099}"
docker start todoer-dev-pg >/dev/null 2>&1 ||
	docker run -d --name todoer-dev-pg -e POSTGRES_PASSWORD=dev -p "127.0.0.1:$pg_port:5432" postgres:18-alpine >/dev/null

did="did:plc:devdevdevdevdevdevdevdev"
export ADDR="127.0.0.1:$port" PUBLIC_URL="http://127.0.0.1:$port"
export DATABASE_URL="postgres://postgres:dev@127.0.0.1:$pg_port/postgres"
export ALLOWED_DIDS="$did" DEV_LOGIN_DID="$did"
exec go run .
