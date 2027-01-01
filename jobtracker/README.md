# SalarySleuth Job Tracker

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
`SCRAPE_DESCRIPTION='"offensive security"|"red team"'`. This is a trusted shell environment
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

Visitors who aren't signed in can read, filter and text-search the listed jobs.
The same role in several places is one card that lists each place. Typical
pay shows the usual posted range for the jobs in the list, by specialty, level,
state or company. A daily summary is kept in `pay_history.json`, so changes over
time can be shown later. Filters are kept after the `#` in the address, so a copied link opens the same list. Which
jobs are new since the last visit is remembered in the browser only.
Saving jobs, history, alerts and new searches need an account; refresh and Admin
need an admin.

### What jobs ask for

Cards show the years of experience, security clearance, citizenship and visa
sponsorship a description mentions, and its first few requirements, with
filters for them. The scraper reads these with fixed rules in
`internal/utils/details.go`, which say nothing when the wording is unclear, so
check the posting before relying on them. Export-control wording that also accepts
anyone who can get an export authorization is shown as such, and doesn't count as
closed to visa holders. Company boards send descriptions with
their listings; LinkedIn's are read from each job's page, together with pay.

Skills come from a fixed list of about 500 in `internal/utils/skills.go`, for technical work and
for fields such as accounting, sales, law, teaching, health care and the trades, matched mainly in
the parts that say what is required or helps, up to 12 a job with the required
ones first. Names that are also ordinary words, such as Go, R, C or Rust, count
only next to another skill or a word like "programming". Teams to work with, as in
"partner with Procurement", and fields of study aren't taken for skills. The skill filter needs
every skill you add, and **Typical pay** shows which skills the jobs ask for most.

Scans keep the text of each description in `postings/` in the data folder, for
later features. It is never sent to visitors, backups leave it out, and a text no
saved job has used for 90 days is deleted. When the rules for LinkedIn pages
change, rename the stored `details_checked_*` field so that they are read again.

### Posting dates and job history

Cards say when a job was posted, as its source states it. A date can be when a
posting was drafted, and LinkedIn may show when it was last listed. "New" still
means new to you, and alerts go by when the tracker first saw a job.

Each scan adds what changed to `job_events/<month>.jsonl` in the data folder:
one line each for jobs opened, closed, or with new or different pay, and one for
the scan itself. Every month starts with the jobs then open, so a file can be
read alone. A company board that wasn't read completely closes nothing.
LinkedIn never lists everything, so its jobs are "unseen" after 14 days rather
than closed. A job that is still posted but no longer fits a list is "dropped".
After adding boards or loosening rules, "opened" jobs can be old: check their
posting date. The record can't be rebuilt, so a restore keeps the newer one.

### How much the site is used

Admin shows daily totals of visits, searches, lists and jobs opened, jobs saved
and sign-ups, and which search engines visits came from. Only the totals are
kept, for two years in `usage.json`: no addresses, cookies, search words or
names, and any other site is just "other". Admins and known bots aren't counted.
A restore keeps the totals counted since the backup.

### Ready-made lists

Software engineering, DevOps and SRE, data and product management jobs in the
United States have lists of their own, which open at once from their buttons
instead of needing a search. The daily scan updates them after the main list,
reading the company boards once for all of them and fewer LinkedIn pages, and
keeps them in `lists/`. `docker compose run --rm scraper lists` updates only
these lists. A tracker with its own `SCRAPE_DESCRIPTION` doesn't get them; their
buttons start a search as before. More can be added in `lists.go`.

### How a job's pay compares

Cards in the main and ready-made lists say when posted pay is in the top 10% or
25%, typical, or lower than most. The middle of the range is compared with other
US employers' jobs of the same level, and in the same security specialty when
enough of them post pay. Every employer counts the same, however many jobs it
posts. Nothing is shown with fewer than 20 jobs from 8 other employers, for other
currencies, or when the top of a range is over twice its bottom. It doesn't
account for place or experience beyond the level in the title.

### What a scan covers

The daily scan runs several searches, set by `SCRAPE_DESCRIPTION` in `.env`:
separate them with `|`, and quote exact phrases. Leave it out for the default,
`"offensive security"|"red team"|"attack engineer"|"penetration tester"|Horizon3.ai attack engineer|SailPoint red team|"security engineer"|cybersecurity`.
It also reads every security job from about 75 companies on Greenhouse, 22 on
Lever and 103 on Ashby; the lists are in `internal/scraper`.
The main list keeps every security job except business and guard roles, by the
`exclude` rules in `config.yaml`; add words there for a narrower list.
Every day it reads LinkedIn jobs from the last 2 days for every search, and then
jobs from the last 30 days for a quarter of the searches, in turn. It reads up to `SCRAPE_PAGES` pages of 10
for each search in the United States and a quarter as many worldwide. LinkedIn never lists everything in one scan, so its
jobs stay for 14 days after they were last seen.

Searches cover the United States. Tick **Include international jobs** to show
jobs elsewhere in the list and to search worldwide too.

**Posted pay:** LinkedIn shows most pay only on each job's own page. The tracker
reads those pages one at a time, about one every 1 to 2 seconds, and only once
per job. A daily scan can take up to an hour, mostly for LinkedIn. After it,
the web server reads up to 15 more pages every few minutes until none are left. A search
shows its jobs first and adds pay for up to 90 seconds. Public searches can read
600 of those pages an hour in total.

### Opening the site to everyone

Both settings are off unless set to `true` in `.env`, and take effect on restart:

- `WEB_PUBLIC_SEARCH`: visitors can search for any job without an account.
- `WEB_OPEN_SIGNUP`: anyone can create a regular account without an invitation.

Each new search scrapes other sites from this server, so these limits apply:

| | New searches | Notes |
| --- | --- | --- |
| Visitor | 5 an hour, 15 a day per address | 100 a day for all visitors |
| Self-registered account | 10 an hour, 30 a day | 40 a day per address; no alerts or schedules |
| All public searches | 30 an hour, 150 a day | Visitors and self-registered accounts |
| Invited account or admin | No count | As before |

Public searches read up to 5 pages per site, and use at most two of the four
search places, and show up to 300 jobs per site. A public search completed in the
last 6 hours is answered from memory and doesn't count, up to 60 an hour per
address. Invited accounts always get a fresh search, which isn't shared. New accounts are limited to 3 a
day per address, 50 a day in total and 1,000 altogether. IPv6 /48 networks get
three times the per-address limit. Counts are kept in memory and clear on
restart. Behind a proxy, `WEB_BEHIND_PROXY=true` is needed to tell visitors apart.

Accounts have no email address. Instead, sign-up shows a one-time recovery code
that sets a new password, and an admin can create a reset link for a non-admin
account (Admin, Users) that works once within 24 hours. People can change their
password, get a new code or delete their account and its data by clicking their
name. After an admin deletes an account, its name can't be registered again
without an invitation while its files remain.
Saved jobs can be marked as applied, interviewing, offer or rejected, with a note.
Every account keeps at most 1,000 saved jobs, 500 history entries and the
results of its last 50 searches.

### Company and pay pages

`/companies`, `/company/<name>`, `/pay`, `/pay/<role>` and `/pay/<role>/<state>` are
plain pages for search engines and link previews. They are made again after each
scan, held in memory, and use company job boards only, never LinkedIn. Companies
with under 5 open roles have a page but ask search engines to skip it, and a pay
page needs 20 roles from 8 employers. Set `WEB_SITE_URL` for `/sitemap.xml` and
canonical links.

### What earlier scans saw

A job on a company board says when it was posted again after being taken down
(within 60 days, with a newer date and no other opening for the same role and
place), and when its posted pay went up or down. This comes from the job history,
so it only covers the time since that began.

### Resume: what fits you

*Resume* in the top bar, or `/resume`, takes years of experience, skills, clearance, work permission,
places and pay wanted. Each job is then compared in the browser with what its
description names: cards say what matches and what is missing, *Best matches for you* sorts
by it, and *Strong matches only* keeps jobs where the person has three quarters of what
is named, at least three skills among it, and nothing rules them out. What a job doesn't say never counts against anyone. Signed out, the
profile stays in the browser; with an account it is stored in `profiles/`, only its
owner can read it, and it is deleted with the account.

A resume (PDF, Word or pasted text) can fill in the skills and years. It is read in the
visitor's browser and the file is never sent, so there is no upload to attack. The
reader (`resume/reader.mjs`) runs in a worker whose Content-Security-Policy allows no
network access, and it is stopped after 30 seconds. Skill names, a number of years and
plain text come back. The skills and years are for the visitor to check before saving;
the text stays in the page's memory until it is left.

The same panel then says what the details mean for the list being shown: how many strong
matches there are and what they pay, which skill would give the most new ones, how much
each of the person's skills is asked for, and the specialties and companies that fit
best. It is worked out in the browser (`page/insights.js`), and typical pay needs 5 jobs
from 3 employers. It also names the strong matches that are new since the last visit in that
browser and those that have left the list. For someone signed in, the day's number of strong
matches is kept with their profile (`POST /api/profile/matches`, one count a day for a year,
deleted with it) and drawn as a chart.

*Tailor your resume* (`page/tailor.js`) says what to change for a whole group of jobs: the
person's strong matches, the whole list, or one specialty or level in it. From where the resume
names each skill, it says what to put first, what is listed but never shown at work, where the
usual name is missing, and what these jobs ask for that isn't there. It quotes lines that are
in the resume and never writes new ones. It works for any list or search, signed in or not,
and nothing is sent: the resume's text stays in the page's memory until it is left.

*Get AI feedback* compares a resume with up to eight jobs from the list that fit best,
and says what is strong, what is missing and what to change. It is for signed-in people,
and only when they press the button: the resume's text, without email addresses, phone
numbers and links, and what those jobs ask for go to a model on
[Ollama's cloud](https://docs.ollama.com/cloud), which says it keeps neither. Nothing is
stored or logged here either (the last answer stays in the person's browser until they
delete it or log out), and LinkedIn's jobs are never sent. It needs an
`OLLAMA_API_KEY` in `.env` and is hidden without one. To keep anyone from using up the
account: 3 requests a day for each account (20 for an admin), 6 for each address, 15 for
the site, one at a time for each person and two for everyone, and at most
`OLLAMA_MONTHLY_REQUESTS` a month (300 unless set). The site's counts are kept
in `ollama_use.json`, are added to before each request, and the month's is shown on the
admin page; the limits for an account and an address start again with the tracker.
`OLLAMA_MODEL` picks another model.

`resume/pdf.min.mjs` and `pdf.worker.min.mjs` are Mozilla's
[PDF.js](https://github.com/mozilla/pdf.js) 6.5.438 (Apache 2.0), copied unchanged from
`legacy/build` in the `pdfjs-dist` npm package. To update them, copy both files from a
newer package and put their new checksums in `resume_test.go`.

### Offers

A saved job in the *Offer* stage takes the offer's base pay, bonus, sign-on, equity
with its vesting, and benefits. Two or more are shown side by side, by first year
and by four-year average, before tax; for shares that can't be sold yet also as if
they end up worth nothing. *Compare with other companies* sets the base against what
other companies' own job boards post for the same kind of role and level, in the same
state when at least five companies there post pay, and names the nearest higher
ranges. Offers are stored in `saved_jobs/` and only their owner sees them.

*Draft a message* asks for more pay in the visitor's name. Claude writes it from the
company, job title, offered base, the amount to ask for and up to five of those
postings; nothing else is sent, and only when someone presses the button. A draft with
a figure it wasn't given is thrown away. It needs an `ANTHROPIC_API_KEY` in `.env`
from the [Claude Console](https://platform.claude.com/), and without one it is hidden.
`CLAUDE_MONTHLY_LIMIT_USD` (50 unless set) stops all requests for the month: each one
is counted in `claude_spend.json` at the most it can cost before it is sent, then
corrected. The admin page shows the total. Prices are set in `claude.go`; a limit in
the Console as well is a good idea. An account gets 5 drafts a day, the site 60;
those counts start again when the site restarts, the month's total doesn't. A restored
backup keeps the higher total.

### RSS feeds

*RSS feed* copies an address such as `/feed.xml?list=devops&remote=1` that gives
the roles first seen in the last 30 days, with the list's filters in the address.
It needs no account. LinkedIn jobs are left out, as on the other public pages.

### Job alerts

With `WEB_SITE_URL` set, every account can choose *Alert me to new ones* above the
security list or a ready-made list, up to 10 times, and get the new jobs that match
at most once a day. Searches for other jobs are not covered. Alerts can go to up to
five Discord channels and browsers, and to email with `SMTP_HOST` and `SMTP_FROM`
set as well (see `.env.example`):

- **Discord:** paste a channel's webhook address. Only `https://discord.com/api/webhooks/…`
  is accepted. The address is stored but never shown again.
- **Browser:** standard web push, to the push services of Chrome, Firefox, Safari and
  Edge only. The message itself is empty; the browser then asks this site what is
  new. The site signs with its own key, `push_key.json`. On an iPhone, the site must
  be on the home screen.
- **Email:** an address gets nothing but a code until its owner enters it, and each
  email has a link that stops them without signing in. The site sends up to 200
  emails and 60 codes a day.

A place that refuses five messages in a row, or that no longer exists, is removed; one
that can't be reached is tried again, at least daily. A job
whose pay is found later than half an hour after the scan can miss a minimum pay
alert.

The Admin panel's Job Sources list shows how the last scan of each job site went.
With `TELEGRAM_BOT_TOKEN` and `TELEGRAM_CHAT_ID` set, the tracker also messages that
chat when a source fails, finds less than half its usual jobs (a quarter for LinkedIn), or no scan finishes
for 26 hours (`SCAN_LATE_HOURS`), and again when it recovers.
Only admins can see it.

Failed sign-ins are logged with their address and limited to 10 per address and
50 per account in 15 minutes (30 per IPv6 /48 network). The account limit doesn't
apply to an address that signed in to that account in the last 30 days. Someone
guessing from many addresses can still block sign-in from new addresses. Counts
and remembered addresses clear on restart; people signed in are not affected. Behind a reverse proxy, set `WEB_BEHIND_PROXY=true`
so visitors are counted separately, but only if the proxy replaces any
`X-Real-Ip` a visitor sends. The session cookie is HTTPS-only when the
connection is HTTPS or the proxy sends `X-Forwarded-Proto: https`.

Passwords are stored with PBKDF2-HMAC-SHA256. Accounts from older versions are
upgraded at their next sign-in, and **older versions can't read an upgraded
password**: if you go back, restore `users.json` from a backup made before.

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
`tokens.json`, `saved_jobs/`, `history/`, `search_results/`, `alerts/`, `email_alerts/`, `profiles/`,
`last_refresh.json` and any per-user UI state. These include private account and
Telegram settings. Restrict filesystem/backup access. Existing JSON formats load
without migration. History/results keep their existing 30-day cleanup policy.

## Searches and source health

Custom search status/results/cancellation belong to the signed-in user (or the
visitor's browser) and a run ID. A replacement cancels only that user's older run; late results cannot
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

The container starts as root only to hand `data/` to an ordinary user, then runs
the tracker and scraper as that user: the owner of `data/`, or ID 10001 if that
is root. `config.yaml` must be readable by that user (`chmod 644`). Memory is
limited to 1 GB. The container's files are read-only apart from `data/` and an
in-memory `/tmp`.

On a server that also runs other things, keep the container off its private
networks, so that a break-in can't spread to them. In
`docker-compose.override.yml`:

```yaml
services:
  web:
    cap_add: [NET_ADMIN] # Only for setting the rules, before the tracker starts.
    environment:
      NETWORK_GUARD: "on"
      NETWORK_GUARD_ALLOW: "10.0.0.5:4318" # Private address:port pairs it still needs.
      NETWORK_GUARD_FROM: "172.20.0.10"    # Who may connect, such as your proxy. Empty means anyone.
```

The internet stays reachable. Both lists are separated by spaces. If the rules
can't be set, the container stops instead of running without them.

Pull requests build this setup and check its health, sign-in, stored data and
backup/restore. They don't run a live scrape in Docker.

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

## Backup, restore and upgrade

```bash
# Safe while the tracker runs. Choose a private folder outside the checkout.
./run-tracker.sh --backup ~/salarysleuth-backups
./run-tracker.sh --check-backup ~/salarysleuth-backups/salarysleuth-20261228-090000.tar.gz

# Stop the tracker and any scheduled scrape first.
./run-tracker.sh --restore ~/salarysleuth-backups/salarysleuth-20261228-090000.tar.gz
```

A backup is one `.tar.gz` with every data file and a checksum for each. It is read
back and checked before it gets its name. If a data file is already damaged, no
backup is made and the file is named, so a bad file can't pass for a good backup.
Backups contain password hashes and Telegram tokens: keep them private, and keep a
copy on another device. `.env` and `config.yaml` are not included; copy those
yourself. Nothing schedules or deletes backups for you.

Restore checks the whole backup first, then moves your current data into
`before-restore-<time>/` inside the data directory. Delete that folder once you
have checked the result. If a step fails, your data is put back. If the restore is
killed partway, the tracker refuses to start until you run it again. Links to
files are backed up as the files themselves, but restore refuses a data directory
that contains any; links to folders can't be backed up. Restore
refuses while a tracker answers on this machine's `WEB_PORT`; it can't see one on
another port or in another container, or a running scrape. Accounts, passwords,
invitations and enabled alert schedules return to their state in the backup.

With Docker, run the same commands through the scraper service:

```bash
docker compose run --rm --no-deps -v ~/salarysleuth-backups:/backups scraper backup /backups
docker compose stop web
docker compose run --rm --no-deps -v ~/salarysleuth-backups:/backups scraper restore /backups/FILE.tar.gz
docker compose up -d web
```

On Linux, backups made in the container belong to root.

To upgrade:

1. Make a backup, and copy `.env` and `config.yaml`.
2. Stop the web process and disable cron. For Compose use `docker compose stop web`.
3. Update to the chosen revision. Native: restart through `run-tracker.sh` to
   rebuild both binaries. Docker: `docker compose up -d --build web`.
4. Sign in, check saved jobs, history and source health, then re-enable the single
   selected default schedule. To go back, run the old revision and restore the
   backup. Never mix files from different backups.

The CLI and tracker use the same version 1 result stream. Upgrade them together:
older CLI output or unknown warning codes are treated as incomplete, preserving
jobs. Release tagging/publishing behavior is unchanged. See [PR checks](../docs/checks.md).

HTTPS requests verify certificates; no skip-verification fallback exists.
See [connection setup](../readme.md#connections) for explicit proxies and trusted CAs.
