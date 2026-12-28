#!/usr/bin/env bash
# Install the real cron entry and let the real cron daemon run it once, with a
# stand-in for the Go tool so nothing is scraped. Changes the crontab, so it only
# runs on a disposable CI machine.
set -euo pipefail
if [[ "${CI:-}" != true ]]; then echo "Refusing: this changes the crontab. It runs in CI only." >&2; exit 2; fi
root="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)/check out 100%" # Spaces and percent signs need quoting in cron.
mkdir -p "$work"
git -C "$root" archive HEAD | tar -x -C "$work"
cd "$work/jobtracker"
trap 'crontab -r 2>/dev/null || true' EXIT
fail() { echo "FAILED: $*" >&2; cat logs/*.log 2>/dev/null || true; crontab -l; exit 1; }

# "go build -o FILE ..." writes a stand-in program that records how it was run.
cat > "$work/fake go" <<'STUB'
#!/bin/bash
while [[ $# -gt 0 ]]; do if [[ "$1" == -o ]]; then out="$2"; fi; shift; done
printf '#!/bin/bash\necho "ran: $* DATA_DIR=$DATA_DIR SETTING=$SMOKE_SETTING"\nexit 3\n' > "$out"
chmod +x "$out"
STUB
chmod +x "$work/fake go"
printf 'SMOKE_SETTING=loaded\n' > .env

printf '0 0 1 1 * echo unrelated\n' | crontab -
export GO_BIN="$work/fake go" CRON_SCHEDULE='* * * * *'
./install-cron.sh --native
./install-cron.sh --native
[[ "$(crontab -l | grep -c 'SalarySleuth:')" == 1 ]] || fail "installing twice did not leave exactly one entry"
crontab -l | grep -q 'echo unrelated' || fail "unrelated entry was lost"

if ! pgrep -x cron >/dev/null; then sudo service cron start; fi
for _ in $(seq 1 50); do
    if grep -qs '^ran: ' logs/scraper_*.log; then break; fi
    sleep 2
done
grep -hs '^ran: -scrape -pages 20 -description Offensive Security DATA_DIR=.*/check out 100%/jobtracker/data SETTING=loaded$' logs/scraper_*.log || fail "cron did not run the scraper as expected"

# A failed scrape must stay a failure through the logging script.
status=0
./run-scraper.sh >/dev/null 2>&1 || status=$?
[[ $status == 3 ]] || fail "scraper failure was reported as exit $status"
echo "ok: cron ran the installed entry, kept other entries, and failures are reported"
