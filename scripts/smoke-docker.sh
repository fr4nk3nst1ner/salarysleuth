#!/usr/bin/env bash
# Build the supplied Docker setup and check it with made-up data: health, sign-in,
# saved data across container replacement, and backup/restore. No live searches.
# Runs on a copy, so a real .env or data directory is never touched.
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"
git -C "$root" archive HEAD | tar -x -C "$work"
cd "$work/jobtracker"
export COMPOSE_PROJECT_NAME="salarysleuth-smoke-$$"
image="$COMPOSE_PROJECT_NAME:test" # Never replace the image a real setup uses.
sed -i.bak "s|image: salarysleuth-tracker:local|image: $image|" docker-compose.yml
grep -q "image: $image" docker-compose.yml
url=http://127.0.0.1:9090
password="$(od -An -N16 -tx1 /dev/urandom | tr -d ' \n')"
finish() {
    status=$?
    if [[ $status -ne 0 ]]; then docker compose logs --no-color --tail 50 || true; fi
    trap - EXIT
    docker compose down --volumes --remove-orphans >/dev/null 2>&1 || true
    # Container-written files belong to root on Linux.
    docker run --rm -v "$work:/work" --entrypoint /bin/sh "$image" -c 'rm -rf /work/jobtracker/data /work/backups' >/dev/null 2>&1 || true
    docker image rm "$image" >/dev/null 2>&1 || true
    rm -rf "$work" || true
    exit "$status"
}
trap finish EXIT
fail() { echo "FAILED: $*" >&2; exit 1; }
api() { curl -fsS -b "$work/cookies" -c "$work/cookies" -H 'Content-Type: application/json' "$@"; }
sign_in() { api -d "{\"username\":\"smoke\",\"password\":\"$password\"}" "$url/api/auth/login" >/dev/null; }
saved() { api "$url/api/saved/ids"; }

printf 'WEB_USERNAME=smoke\nWEB_PASSWORD=%s\n' "$password" > .env
chmod 600 .env
mkdir -p "$work/backups"
docker compose config --quiet
docker compose build web
docker compose up -d --wait --wait-timeout 90 web
echo "ok: image builds and its health check passes"

[[ "$(curl -s -o /dev/null -w '%{http_code}' "$url/api/saved")" == 401 ]] || fail "signed-out request was not refused"
sign_in
api -d '{"job_id":"smoke-kept"}' "$url/api/saved" >/dev/null
docker compose up -d --force-recreate --wait --wait-timeout 90 web
sign_in
[[ "$(saved)" == *smoke-kept* ]] || fail "saved job lost when the container was replaced"
echo "ok: sign-in works and data survives a new container"

tool() { docker compose run --rm --no-deps -v "$work/backups:/backups" scraper "$@"; }
if tool backup /not-mounted; then fail "backup into the container itself was accepted"; fi
tool backup /backups
file="$(basename "$(ls "$work"/backups/salarysleuth-*.tar.gz)")"
tool check-backup "/backups/$file"
api -d '{"job_id":"smoke-later"}' "$url/api/saved" >/dev/null
docker compose stop web
tool restore "/backups/$file"
docker compose up -d --wait --wait-timeout 90 web
sign_in
[[ "$(saved)" == '["smoke-kept"]' ]] || fail "restore did not bring back the backup: $(saved)"
echo "ok: backup and restore work in Docker"

# The scraper must reach the bundled CLI and trust store without a live search.
docker compose run --rm --no-deps --entrypoint /app/salarysleuth scraper -help >/dev/null 2>&1 || fail "CLI does not run in the image"
docker compose run --rm --no-deps --entrypoint /bin/sh scraper -c 'test -s /etc/ssl/certs/ca-certificates.crt' || fail "image has no certificate store"
echo "ok: scraper binary and certificate store are present"
