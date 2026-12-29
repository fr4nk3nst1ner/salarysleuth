#!/bin/bash
# Native runner: load trusted local environment, rebuild both modules, then run.
set -euo pipefail
umask 077
CALLER_DIR="$PWD"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PROJECT_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
cd "$SCRIPT_DIR"
if [[ -f .env ]]; then
    set -a
    source .env
    set +a
fi
export DATA_DIR="${DATA_DIR:-$SCRIPT_DIR/data}"
if [[ "$DATA_DIR" != /* ]]; then export DATA_DIR="$SCRIPT_DIR/$DATA_DIR"; fi
export SALARYSLEUTH_BIN="$PROJECT_ROOT/salarysleuth"
GO_BIN="${GO_BIN:-go}"
PAGES="${SCRAPE_PAGES:-20}"
DESCRIPTION="${SCRAPE_DESCRIPTION:-}" # Empty: the tracker's default searches.
PORT="${WEB_PORT:-9090}"
MODE=scrape
BACKUP_MODE=
TARGET=
usage() {
    echo "Usage: $0 [--web-only|--web] [--pages N] [--description TEXT] [--port N]"
    echo "       $0 --backup FOLDER | --check-backup FILE | --restore FILE"
    echo "Default: scrape once. --web scrapes then starts web; --web-only starts web without scraping."
}
while [[ $# -gt 0 ]]; do
    case "$1" in
        --web-only) MODE=web; shift ;;
        --web) MODE=both; shift ;;
        --pages|--description|--port)
            if [[ $# -lt 2 ]]; then usage >&2; exit 2; fi
            case "$1" in
                --pages) PAGES="$2" ;;
                --description) DESCRIPTION="$2" ;;
                --port) PORT="$2" ;;
            esac
            shift 2 ;;
        --backup|--check-backup|--restore)
            if [[ $# -lt 2 || -z "$2" ]]; then usage >&2; exit 2; fi
            if [[ -n "${TARGET:-}" ]]; then echo "Use one of --backup, --check-backup and --restore." >&2; exit 2; fi
            BACKUP_MODE="${1#--}"
            TARGET="$2"
            if [[ "$TARGET" != /* ]]; then TARGET="$CALLER_DIR/$TARGET"; fi
            shift 2 ;;
        --help|-h) usage; exit 0 ;;
        *) usage >&2; exit 2 ;;
    esac
done
if [[ -n "${BACKUP_MODE:-}" ]]; then
    if [[ "$MODE" != scrape ]]; then echo "--$BACKUP_MODE can't be combined with --web or --web-only." >&2; exit 2; fi
    "$GO_BIN" build -mod=vendor -o "$SCRIPT_DIR/jobtracker" .
    exec "$SCRIPT_DIR/jobtracker" "-$BACKUP_MODE" "$TARGET" -port "$PORT"
fi
mkdir -p "$DATA_DIR"
# Go's build cache keeps this cheap while checking changed sources/dependencies.
(cd "$PROJECT_ROOT" && "$GO_BIN" build -mod=vendor -o "$SALARYSLEUTH_BIN" ./cmd/salarysleuth)
"$GO_BIN" build -mod=vendor -o "$SCRIPT_DIR/jobtracker" .
if [[ "$MODE" != web ]]; then
    "$SCRIPT_DIR/jobtracker" -scrape -pages "$PAGES" -description "$DESCRIPTION"
fi
if [[ "$MODE" != scrape ]]; then
    exec "$SCRIPT_DIR/jobtracker" -web -port "$PORT"
fi
