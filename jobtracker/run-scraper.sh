#!/bin/bash
# Logged native scrape; run-tracker owns environment loading and both rebuilds.
set -euo pipefail
umask 077
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
LOG_DIR="${LOG_DIR:-$SCRIPT_DIR/logs}"
mkdir -p "$LOG_DIR"
LOG_FILE="$LOG_DIR/scraper_$(date +%Y%m%d_%H%M%S).log"
if "$SCRIPT_DIR/run-tracker.sh" "$@" 2>&1 | tee -a "$LOG_FILE"; then
    echo "Scraper completed; log: $LOG_FILE"
else
    status=$?
    echo "Scraper failed (exit $status); log: $LOG_FILE" >&2
    exit "$status"
fi
