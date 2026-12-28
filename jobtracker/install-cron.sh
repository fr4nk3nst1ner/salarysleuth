#!/bin/bash
# Install one local cron entry; --dry-run never changes the person's crontab.
set -euo pipefail
umask 077
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
MODE=docker
DRY_RUN=false
while [[ $# -gt 0 ]]; do
    case "$1" in
        --native) MODE=native ;;
        --docker) MODE=docker ;;
        --dry-run) DRY_RUN=true ;;
        *) echo "Usage: $0 [--native|--docker] [--dry-run]" >&2; exit 2 ;;
    esac
    shift
done
shell_quote() {
    printf "'%s'" "$(printf '%s' "$1" | sed "s/'/'\"'\"'/g")"
}
if [[ "$MODE" == native ]]; then
    tool="${GO_BIN:-go}"
    tool_path="$(command -v "$tool" || true)"
    command="GO_BIN=$(shell_quote "${tool_path:-$tool}") $(shell_quote "$SCRIPT_DIR/run-scraper.sh")"
    schedule="${CRON_SCHEDULE:-0 9 * * 1}"
else
    tool="${DOCKER_BIN:-docker}"
    tool_path="$(command -v "$tool" || true)"
    command="cd $(shell_quote "$SCRIPT_DIR") && $(shell_quote "${tool_path:-$tool}") compose run --rm --no-deps scraper scrape >> $(shell_quote "$SCRIPT_DIR/data/cron.log") 2>&1"
    schedule="${CRON_SCHEDULE:-0 9 * * 0}"
fi
# Cron treats percent specially even inside shell quotes.
line="$schedule $command # SalarySleuth: $SCRIPT_DIR"
line="${line//%/\\%}"
if [[ "$DRY_RUN" == true ]]; then printf '%s\n' "$line"; exit 0; fi
if [[ -z "$tool_path" ]]; then echo "Install $tool first, or use --dry-run to preview." >&2; exit 1; fi
command -v crontab >/dev/null
mkdir -p "$SCRIPT_DIR/data"
existing="$(mktemp)"
next="$(mktemp)"
errors="$(mktemp)"
trap 'rm -f "$existing" "$next" "$errors"' EXIT
if ! LC_ALL=C crontab -l >"$existing" 2>"$errors"; then
    if ! grep -q 'no crontab for' "$errors"; then cat "$errors" >&2; exit 1; fi
    : >"$existing"
fi
# Replace this checkout's marked entry (or its old unmarked runner), keep others.
# Compare with the path as written to the crontab, where percent is escaped.
# ENVIRON, unlike -v, leaves backslashes alone.
CRON_DIR="${SCRIPT_DIR//%/\\%}" awk '
    BEGIN { dir = ENVIRON["CRON_DIR"]; marker = "# SalarySleuth: " dir }
    index($0,marker) { next }
    index($0,dir "/run-scraper.sh") || index($0,dir "/run-tracker.sh") { next }
    index($0,dir) && index($0,"docker compose run --rm scraper scrape") { next }
    { print }
' "$existing" >"$next"
printf '%s\n' "$line" >>"$next"
crontab "$next"
echo "Installed $MODE schedule: $schedule (host cron timezone)."
echo "Preview with --dry-run; edit or remove it with crontab -e."
