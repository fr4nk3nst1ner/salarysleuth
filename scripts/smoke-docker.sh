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
    docker rm -f "$COMPOSE_PROJECT_NAME-neighbour" "$COMPOSE_PROJECT_NAME-guarded" >/dev/null 2>&1 || true
    docker compose down --volumes --remove-orphans >/dev/null 2>&1 || true
    # Container-written files belong to another user on Linux.
    docker run --rm -v "$work:/work" --entrypoint /bin/sh "$image" -c 'rm -rf /work/jobtracker/data /work/backups' >/dev/null 2>&1 || true
    docker image rm "$image" >/dev/null 2>&1 || true
    rm -rf "$work" || true
    exit "$status"
}
trap finish EXIT
fail() { echo "FAILED: $*" >&2; exit 1; }
api() { curl -fsS -b "$work/cookies" -c "$work/cookies" -H 'Content-Type: application/json' "$@"; }
sign_in() { api -d "{\"username\":\"smoke\",\"password\":\"$password\"}" "$url/api/auth/login" >/dev/null; }
saved() { api "$url/api/saved" | grep -o '"job_id":"[^"]*"' | cut -d'"' -f4; } # One ID a line.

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

# Files left by an older version belong to root; the tracker must take them over.
in_web() { docker compose exec -T web "$@"; }
docker compose exec -T -u 0 web sh -c 'chown -R 0:0 /app/data && chmod 600 /app/data/users.json'
docker compose up -d --force-recreate --wait --wait-timeout 90 web
sign_in
[[ "$(saved)" == *smoke-kept* ]] || fail "tracker cannot read data left by an older version"
status="$(in_web cat /proc/1/status)"
[[ "$(awk '/^Uid:/{print $2}' <<<"$status")" != 0 ]] || fail "tracker runs as root"
[[ "$(awk '/^CapEff:/{print $2}' <<<"$status")" == 0000000000000000 ]] || fail "tracker kept root powers"
[[ "$(in_web cat /sys/fs/cgroup/memory.max)" == 1073741824 ]] || fail "memory limit is not applied"
echo "ok: tracker runs without root and takes over older files"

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
[[ "$(saved)" == smoke-kept ]] || fail "restore did not bring back the backup: $(saved)"
echo "ok: backup and restore work in Docker"

for _ in $(seq 10); do curl -s -o /dev/null -d '{"username":"smoke","password":"wrong"}' "$url/api/auth/login"; done
[[ "$(curl -s -o /dev/null -w '%{http_code}' -d '{"username":"smoke","password":"wrong"}' "$url/api/auth/login")" == 429 ]] || fail "password guessing is not limited"
[[ "$(curl -s -o /dev/null -w '%{http_code}' "$url/")" == 200 ]] || fail "blocked sign-in also blocked the public page"
echo "ok: repeated wrong passwords are refused"

# A break-in must not be able to change the program or reach the neighbours.
if in_web sh -c 'touch /app/x' 2>/dev/null; then fail "the program folder is writable"; fi
for program in go gcc python3 wget; do
    if in_web sh -c "command -v $program" >/dev/null; then fail "image has $program, which it does not need"; fi
done
address() { docker inspect "$1" --format '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}'; }
reaches() { docker exec -u 1000:1000 "$1" timeout 4 bash -c "exec 3<>/dev/tcp/$2/$3" 2>/dev/null; }
web="$(docker compose ps -q web)"
network="$(docker inspect "$web" --format '{{range $name, $_ := .NetworkSettings.Networks}}{{$name}}{{end}}')"
neighbour="$COMPOSE_PROJECT_NAME-neighbour" guarded="$COMPOSE_PROJECT_NAME-guarded"
as_tracker=(-d --network "$network" --cap-drop ALL --cap-add CHOWN --cap-add DAC_OVERRIDE --cap-add SETGID --cap-add SETUID
    --security-opt no-new-privileges:true --read-only --tmpfs /tmp --env-file .env -e WEB_BIND_HOST=0.0.0.0)
docker run --name "$neighbour" "${as_tracker[@]}" "$image" >/dev/null
docker run --name "$guarded" "${as_tracker[@]}" --cap-add NET_ADMIN -e NETWORK_GUARD=on \
    -e NETWORK_GUARD_ALLOW="$(address "$web"):9090" -e NETWORK_GUARD_FROM="$(address "$web")" "$image" >/dev/null
for name in "$neighbour" "$guarded"; do
    for _ in $(seq 30); do docker exec "$name" curl -fsS http://127.0.0.1:9090/health >/dev/null 2>&1 && break; sleep 1; done
done
docker exec "$guarded" curl -fsS http://127.0.0.1:9090/health >/dev/null || { docker logs "$guarded"; fail "guarded tracker does not start"; }
reaches "$web" "$(address "$neighbour")" 9090 || fail "without the guard, neighbours should be reachable"
if reaches "$guarded" "$(address "$neighbour")" 9090; then fail "the guard let a neighbour be reached"; fi
if reaches "$guarded" 169.254.169.254 80; then fail "the guard let the cloud's metadata address be reached"; fi
reaches "$guarded" "$(address "$web")" 9090 || fail "the guard blocked an address it was told to allow"
reaches "$guarded" github.com 443 || fail "the guard blocked the internet"
reaches "$web" "$(address "$guarded")" 9090 || fail "the guard blocked a caller it was told to accept"
if reaches "$neighbour" "$(address "$guarded")" 9090; then fail "the guard accepted another caller"; fi
if docker exec -u 1000:1000 "$guarded" nft delete table inet guard 2>/dev/null; then fail "the tracker's user can remove the guard"; fi
[[ "$(docker exec "$guarded" awk '/^Cap(Prm|Eff):/{print $2}' /proc/1/status | sort -u)" == 0000000000000000 ]] || fail "guarded tracker kept root powers"
if timeout 30 docker run --rm "${as_tracker[@]:1}" -e NETWORK_GUARD=on "$image" >/dev/null 2>&1; then fail "tracker started without the guard it was told to use"; fi
echo "ok: read-only, and the network guard keeps it off its neighbours"

# The scraper must reach the bundled CLI and trust store without a live search.
docker compose run --rm --no-deps --entrypoint /app/salarysleuth scraper -help >/dev/null 2>&1 || fail "CLI does not run in the image"
docker compose run --rm --no-deps --entrypoint /bin/sh scraper -c 'test -s /etc/ssl/certs/ca-certificates.crt' || fail "image has no certificate store"
echo "ok: scraper binary and certificate store are present"
