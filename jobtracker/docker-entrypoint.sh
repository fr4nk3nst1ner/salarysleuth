#!/bin/bash
set -euo pipefail
umask 077
export DATA_DIR="${DATA_DIR:-/app/data}"
export SALARYSLEUTH_BIN="${SALARYSLEUTH_BIN:-/app/salarysleuth}"
mkdir -p "$DATA_DIR"
cd /app
run_scraper() {
    /app/jobtracker -scrape -pages "${SCRAPE_PAGES:-20}" -description "${SCRAPE_DESCRIPTION:-Offensive Security}"
}
start_web() {
    exec /app/jobtracker -web -port "${WEB_PORT:-9090}"
}
case "${1:-web}" in
    scrape) run_scraper ;;
    web) start_web ;;
    scrape-and-web) run_scraper; start_web ;;
    backup|check-backup|restore)
        if [[ $# -ne 2 ]]; then echo "Usage: $1 PATH" >&2; exit 2; fi
        # A folder that isn't mounted disappears with the container.
        if [[ "$1" == backup ]] && [[ ! -d "$2" || "$(df --output=target "$2" | tail -1)" == / ]]; then
            echo "$2 is not an existing mounted folder. Add -v /your/folder:$2 to docker compose run." >&2; exit 2
        fi
        exec /app/jobtracker "-$1" "$2" ;;
    *) echo "Usage: [web|scrape|scrape-and-web|backup FOLDER|check-backup FILE|restore FILE]" >&2; exit 2 ;;
esac
