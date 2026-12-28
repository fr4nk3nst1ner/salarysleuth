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
    *) echo "Usage: [web|scrape|scrape-and-web]" >&2; exit 2 ;;
esac
