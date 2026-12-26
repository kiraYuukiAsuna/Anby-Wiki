#!/bin/sh
set -eu

ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
DOCKERFILE="$ROOT/Dockerfile"
COMPOSE_FILE="$ROOT/infra/deploy/compose.production.yml"
EXAMPLE_ENV="$ROOT/infra/deploy/.env.example"
DEV_EXAMPLE_ENV="$ROOT/.env.example"

fail() {
  echo "deploy config: $*" >&2
  exit 1
}

python3 -m unittest discover -s "$ROOT/scripts" -p 'production_environment_test.py'
[ "$(grep -Ec 'proxy_set_header[[:space:]]+X-Forwarded-For[[:space:]]+\$remote_addr;' "$ROOT/infra/deploy/nginx/anby-wiki.conf")" -eq 2 ] ||
  fail "Nginx must replace client forwarding headers for both API and Web"

grep -Fq 'sh "$ROOT/scripts/cleanup-production.sh"' "$ROOT/scripts/deploy-production.sh" ||
  fail "successful production deployment must run cleanup"
grep -Fq 'docker builder prune --all --force' "$ROOT/scripts/cleanup-production.sh" ||
  fail "production cleanup must remove unused build cache"

if command -v ruby >/dev/null 2>&1; then
  ruby -e "require 'yaml'; YAML.safe_load(File.read(ARGV.fetch(0)), aliases: true)" "$COMPOSE_FILE"
fi

awk 'toupper($1) == "FROM" && toupper($(NF-1)) == "AS" { if (seen[tolower($NF)]++) exit 1 }' "$DOCKERFILE" ||
  fail "duplicate Dockerfile stage name"

for target in api worker web cli migrate ai-kernel; do
  grep -Eq "^FROM .* AS ${target}$" "$DOCKERFILE" ||
    fail "Dockerfile target missing: $target"
done

grep -q '^USER 10001:10001$' "$DOCKERFILE" ||
  fail "Go runtime must use numeric non-root user"
grep -q '^USER 10002:10002$' "$DOCKERFILE" ||
  fail "AI kernel runtime must use numeric non-root user"
grep -q '^USER node$' "$DOCKERFILE" ||
  fail "Web runtime must use non-root node user"

grep -Eq '^    image: getmeili/meilisearch:v[0-9]+\.[0-9]+\.[0-9]+$' "$COMPOSE_FILE" ||
  fail "Meilisearch image must use a fixed semantic version"
grep -q '^  storage-init:' "$COMPOSE_FILE" ||
  fail "production compose must initialize host data directory ownership"
for binding in '../../data/postgres:' '../../data/rustfs:' '../../data/meilisearch:'; do
  grep -Fq "$binding" "$COMPOSE_FILE" || fail "persistent host data binding missing: $binding"
done
grep -Fq '../../data/upload-tmp:/var/lib/anby-wiki/upload-tmp' "$COMPOSE_FILE" ||
  fail "API disk-backed upload temporary directory is missing"
for template in anby-wiki.bootstrap.conf anby-wiki.conf; do
  [ -s "$ROOT/infra/deploy/nginx/$template" ] || fail "Nginx template missing: $template"
done

for name in POSTGRES_DB POSTGRES_USER POSTGRES_PASSWORD S3_ACCESS_KEY S3_SECRET_KEY MEILI_MASTER_KEY AI_CONFIG_MASTER_KEY AI_KERNEL_INTERNAL_TOKEN
do
  grep -q "^${name}=" "$EXAMPLE_ENV" ||
    fail "deployment environment example is missing $name"
done
grep -q '^API_HOST_PORT=' "$EXAMPLE_ENV" ||
  fail "deployment environment example is missing API_HOST_PORT"

for name in $(sed -n 's/^\([A-Z][A-Z0-9_]*\)=.*/\1/p' "$DEV_EXAMPLE_ENV"); do
  case "$name" in
    DATABASE_URL | MEILI_URL | MEILI_API_KEY) continue ;;
  esac
  grep -q "^${name}=" "$EXAMPLE_ENV" ||
    fail "production environment example is missing common variable $name"
done

for target in api worker web cli migrate ai-kernel; do
  grep -Fq "image: anby-wiki-${target}:\${RELEASE_ID:?set RELEASE_ID}" "$COMPOSE_FILE" ||
    fail "local versioned image is missing for $target"
  grep -Eq "^[[:space:]]+target: ${target}$" "$COMPOSE_FILE" ||
    fail "Compose local build target is missing for $target"
done
grep -q 'pull_policy: never' "$COMPOSE_FILE" ||
  fail "application and tool services must forbid registry pulls"
grep -Fq 'AI_CONFIG_MASTER_KEY: "${AI_CONFIG_MASTER_KEY:?set AI_CONFIG_MASTER_KEY}"' "$COMPOSE_FILE" ||
  fail "AI configuration master key injection is missing"
grep -Fq 'AI_KERNEL_INTERNAL_TOKEN: "${AI_KERNEL_INTERNAL_TOKEN:?set AI_KERNEL_INTERNAL_TOKEN}"' "$COMPOSE_FILE" ||
  fail "AI kernel internal token injection is missing"
grep -Fq 'DATABASE_URL: "postgres://${POSTGRES_USER:?set POSTGRES_USER}:${POSTGRES_PASSWORD:?set POSTGRES_PASSWORD}@postgres:5432/${POSTGRES_DB:?set POSTGRES_DB}?sslmode=disable"' "$COMPOSE_FILE" ||
  fail "application DATABASE_URL must be derived from POSTGRES_*"
grep -Fq 'POSTGRES_PASSWORD: "${POSTGRES_PASSWORD:?set POSTGRES_PASSWORD}"' "$COMPOSE_FILE" ||
  fail "PostgreSQL password environment injection is missing"
grep -Fq 'S3_ACCESS_KEY: "${S3_ACCESS_KEY:?set S3_ACCESS_KEY}"' "$COMPOSE_FILE" ||
  fail "application S3 access key environment injection is missing"
grep -Fq 'S3_SECRET_KEY: "${S3_SECRET_KEY:?set S3_SECRET_KEY}"' "$COMPOSE_FILE" ||
  fail "application S3 secret environment injection is missing"
grep -Fq 'SEARCH_BACKEND: ${SEARCH_BACKEND:-meilisearch}' "$COMPOSE_FILE" ||
  fail "production search backend must default to Meilisearch"
grep -Fq 'MEILI_API_KEY: "${MEILI_MASTER_KEY:?set MEILI_MASTER_KEY}"' "$COMPOSE_FILE" ||
  fail "application Meilisearch key must be derived from MEILI_MASTER_KEY"
grep -Fq 'MEILI_MASTER_KEY: "${MEILI_MASTER_KEY:?set MEILI_MASTER_KEY}"' "$COMPOSE_FILE" ||
  fail "Meilisearch master key environment injection is missing"
grep -Fq 'AUTH_REGISTRATION_ENABLED: ${AUTH_REGISTRATION_ENABLED:-false}' "$COMPOSE_FILE" ||
  fail "account registration configuration is missing"
grep -Fq 'IMPORT_UPLOAD_MAX_CONCURRENCY: ${IMPORT_UPLOAD_MAX_CONCURRENCY:-1}' "$COMPOSE_FILE" ||
  fail "API upload concurrency backpressure is missing"
grep -Fq 'TMPDIR: /var/lib/anby-wiki/upload-tmp' "$COMPOSE_FILE" ||
  fail "API multipart temporary directory is missing"
grep -Fq 'TRUSTED_PROXY_IPS: ${TRUSTED_PROXY_IPS:-}' "$COMPOSE_FILE" ||
  fail "API trusted proxy configuration is missing"
grep -Fq '"127.0.0.1:${API_HOST_PORT:-60018}:${API_PORT:-8080}"' "$COMPOSE_FILE" ||
  fail "API must publish only a configurable host loopback port"
grep -Fq 'server 127.0.0.1:__API_HOST_PORT__;' "$ROOT/infra/deploy/nginx/anby-wiki.conf" ||
  fail "Nginx API loopback upstream is missing"
grep -Fq 'proxy_pass http://anby_wiki_api;' "$ROOT/infra/deploy/nginx/anby-wiki.conf" ||
  fail "Nginx must proxy API requests directly to the Go service"
grep -Fq 'proxy_request_buffering off;' "$ROOT/infra/deploy/nginx/anby-wiki.conf" ||
  fail "Nginx API request buffering must remain disabled"
grep -Fq 'proxyClientMaxBodySize: "301mb"' "$ROOT/apps/web/next.config.ts" ||
  fail "Next.js development proxy upload limit is missing"
grep -q '^    stop_grace_period: 2h5m$' "$COMPOSE_FILE" ||
  fail "Worker stop grace period must exceed the two-hour import job timeout"
grep -q 'read_only: true' "$COMPOSE_FILE" || fail "read_only runtime policy missing"
grep -q 'no-new-privileges:true' "$COMPOSE_FILE" || fail "no-new-privileges policy missing"
grep -q 'cap_drop:' "$COMPOSE_FILE" || fail "capability drop policy missing"

latest=$(
  find "$ROOT/backend/migrations" -type f -name '*.up.sql' -exec basename {} \; |
    sed 's/_.*//' |
    sort |
    tail -n 1 |
    sed 's/^0*//'
)
[ -n "$latest" ] || latest=0
expected=$(sed -n 's/^MIGRATION_EXPECTED_VERSION=//p' "$EXAMPLE_ENV")
[ "$expected" = "$latest" ] ||
  fail "example migration target $expected does not match repository latest $latest"

if ! command -v docker >/dev/null 2>&1 || ! docker info >/dev/null 2>&1; then
  echo "deploy config: static checks passed; BLOCKED real compose/image validation (Docker unavailable)"
  exit 0
fi

docker compose --env-file "$EXAMPLE_ENV" -f "$COMPOSE_FILE" config --quiet
echo "deploy config: static and docker compose validation passed"
