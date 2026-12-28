# OffSec Jobs Tracker

The tracker keeps job snapshots, personal searches, saved jobs, history and
optional Telegram schedules. Build and upgrade its CLI and tracker together.

## Native setup

Install a current patched Go release and Bash (checked with Go 1.27.5, also used for release builds and Docker images). The scraper's dependencies require Go 1.26.0 for compatibility; that minimum is not a recommendation to use an old unpatched compiler. This builds both the scraper and tracker. From a fresh clone:

```bash
cd salarysleuth/jobtracker
cp .env.example .env
chmod 600 .env
```

Edit `.env`: choose `WEB_USERNAME` and a new `WEB_PASSWORD` of at least eight
characters. Keep quoted values quoted, for example
`SCRAPE_DESCRIPTION="Offensive Security"`. This is a trusted shell environment
file; the native runner sources it and Compose reads it. Keep it private.

```bash
./run-tracker.sh --web-only
```

Open **http://127.0.0.1:9090/** and sign in. This starts no scrape. The runner
loads the environment, builds both binaries with vendored dependencies every
time (using Go's cache), sets the CLI path, and starts the tracker from the right
directory. It works from another working directory too. `--port N` overrides
`WEB_PORT`; the script's default is 9090. The bare tracker binary's default is
8080, and it reads account settings from its process environment.

Run a default scrape separately when ready:

```bash
./run-scraper.sh
# Optional command overrides:
./run-scraper.sh --pages 2 --description "Application Security"
```

This contacts the configured sources and may notify subscribed users. Logs go
to `jobtracker/logs/scraper_*.log`; incomplete scans exit nonzero through the
logging pipeline. Manage log retention according to your needs.
`run-tracker.sh --web` scrapes once, then starts the web server if it succeeds.

## Accounts and access

The first startup creates the admin only when both bootstrap variables are set.
Existing `users.json` accounts keep their passwords; changing the environment
does not replace them. After bootstrap, remove the password from the environment
file and restart. Admins can create invitation tokens in the Admin panel. A
rejected registration leaves its invitation available.

Without accounts/credentials the app stays in setup mode. Invalid/unreadable
account storage denies access: restore it from backup. Do not delete
`users.json` to bypass authentication. Explicit `WEB_OPEN_MODE=true` enables
local no-login management only while no accounts exist.

Setup/open modes bind loopback unless `WEB_BIND_HOST` overrides it.
Authenticated native installs otherwise bind all interfaces; set
`WEB_BIND_HOST=127.0.0.1` for local access. For remote use, keep login enabled
and put the app behind HTTPS. The supplied Compose file publishes only host
loopback. Health checks report liveness, not authentication or fresh jobs.

Deleting an account removes its alert settings/schedules, invalidates sessions
and cancels its custom searches. Work already issued may finish before deletion
acknowledges; later notification batches and stale writes are rejected. An
already-running scheduled scraper can finish without restoring the deleted
account's alerts. Existing history/saved files keep their existing retention;
deleting an account is not a full personal-data erasure operation.

## Configuration and storage

| Setting | Native runner | Supplied Docker/Compose |
| --- | --- | --- |
| Accounts/environment | `jobtracker/.env` | `jobtracker/.env` passed to both services |
| Filter configuration | `jobtracker/config.yaml` | `/app/config.yaml`, copied into image and mounted read-only from that file |
| Data | `jobtracker/data`, or absolute `DATA_DIR` | `/app/data`, bind-mounted from `jobtracker/data` |
| CLI binary | repository `salarysleuth` | `/app/salarysleuth` |
| Tracker binary | `jobtracker/jobtracker` | `/app/jobtracker` |
| Port | script `WEB_PORT` / `--port`, default 9090 | 9090; host loopback only |

When running the binary directly, export settings yourself, set `DATA_DIR` and
`SALARYSLEUTH_BIN` explicitly, and run from `jobtracker/` to select its YAML.
Other legacy YAML lookup locations are the data directory's parent,
`/app/salarysleuth/jobtracker/config.yaml`, then `/app/config.yaml`.
Restart after editing YAML: it is cached.

YAML category/exclusion keywords, experience levels and certification labels
control filtering/tagging. Experience uses executive, management, senior, mid,
junior precedence; other configured level IDs follow alphabetically. Legacy
`scraper` and some `display` YAML entries do not override runtime flags or the
dashboard's initial controls. Use `SCRAPE_PAGES`, `SCRAPE_DESCRIPTION` or script
flags for scans, and the dashboard controls for the displayed jobs.

Keep the **whole** data directory together: `jobs.json`, `users.json`,
`tokens.json`, `saved_jobs/`, `history/`, `search_results/`, `alerts/`,
`last_refresh.json` and any per-user UI state. These include private account and
Telegram settings. Restrict filesystem/backup access. Existing JSON formats load
without migration. History/results keep their existing 30-day cleanup policy.

## Searches and source health

Custom search status/results/cancellation belong to the signed-in user and a
run ID. A replacement cancels only that user's older run; late results cannot
replace the newer one. Limits are two in-flight runs per user (including canceled
cleanup) and three total, with a five-minute timeout. Finished runs are retained
in memory for up to 30 minutes, capped at 100; history is stored separately.
No-login mode has one shared anonymous owner.

Partial/failed/canceled scans retain useful results and saved jobs. Only final
successful coverage can retire covered listings. HTTP 404 board warnings and
removed-board exclusions retain their companies' saved jobs; the dashboard
distinguishes those from an ordinary no-match result. More than half of attempted
live boards missing makes coverage incomplete. See [company maintenance](../docs/company-boards.md).
Failed refreshes do not consume the daily successful-refresh cooldown.

## Docker

Docker Engine/Desktop and Compose v2 are required. From `jobtracker/`, prepare
`.env` as above, then:

```bash
docker compose config --quiet
docker compose up -d --build web
docker compose logs -f web
# Optional one-off scrape, after the image is built:
docker compose run --rm --no-deps scraper scrape
```

The scraper service is in a maintenance profile, so ordinary `up` starts only
web; targeting it with `run` selects it explicitly. Both use the same built
image, data and configuration. The image default is web, and it also supports
`scrape` and `scrape-and-web`. Rebuild with `up -d --build web` after source
changes; `restart` alone keeps the old binary. Do not run overlapping default
writers against this JSON storage.

Docker was unavailable during this change: image build, Compose runtime,
container health check and container trust-store behavior have not been run.
The files and native/script paths were checked separately.

## Scheduling

Choose **one** default writer: host native cron, host Docker cron, or manual
scrapes. Do not install both cron variants. Preview before installing:

```bash
# Native: Monday 09:00 in host cron timezone
./install-weekly-cron.sh --dry-run
./install-weekly-cron.sh

# Alternative Docker path: Sunday 09:00, preserving its previous default
./install-cron.sh --dry-run
./install-cron.sh
```

Use `CRON_SCHEDULE="0 18 * * 3"` before either installer to choose another
schedule. The installer replaces this checkout's marked entry and preserves
unrelated entries. View/remove it with `crontab -l` / `crontab -e`. Native
cron records the Go executable path and rebuilds both modules; Docker cron uses
the last image you built. Cron timezone is controlled by the host, independently
of the app's `TZ`.

For personal in-app schedules, keep the web process running. Sign in, configure
and verify Telegram in Alerts, then add up to ten schedules. Editing an existing
schedule works at the limit. These schedules use the web process timezone and
run while that process is alive. Telegram is optional for viewing/searching;
configure credentials through the account's Alerts panel for personal delivery.

## Backup and upgrade

1. Stop the web process and disable cron/timers; let in-flight writes finish.
   For Compose use `docker compose stop web`.
2. Copy/archive the entire data directory, `config.yaml` and private `.env` to a
   restricted backup outside the checkout. Preserve permissions. Do not back up
   only `jobs.json`.
3. Update to the chosen revision. Native: restart through `run-tracker.sh` to
   rebuild both binaries. Docker: `docker compose up -d --build web`.
4. Sign in, check existing saved jobs/history and source health, then re-enable
   the single selected default schedule. Restore the whole stopped data snapshot
   if rollback is needed; never mix account/settings files from different backups.

The CLI and tracker use the same version 1 result stream. Upgrade them together:
older CLI output or unknown warning codes are treated as incomplete, preserving
jobs. Release tagging/publishing behavior is unchanged. See [PR checks](../docs/checks.md).

HTTPS requests verify certificates; no skip-verification fallback exists.
See [connection setup](../readme.md#connections) for explicit proxies and trusted CAs.
