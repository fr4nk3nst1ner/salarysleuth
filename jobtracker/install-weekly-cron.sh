#!/bin/bash
# Native weekly entry (Monday 09:00 unless CRON_SCHEDULE is supplied).
set -euo pipefail
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
exec "$SCRIPT_DIR/install-cron.sh" --native "$@"
