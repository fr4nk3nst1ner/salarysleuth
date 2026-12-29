# 💰 $alary $leuth 💰
Program that checks the median salaries of software engineers for companies that have a job posting with a certain keyword in their job description. It searches job boards like LinkedIn for job postings and uses levels.fyi to retrieve salary information for companies.

For the web tracker, accounts, storage, scheduling, backups and upgrading, follow
the [tracker setup guide](jobtracker/README.md). Pull request checks are described
in [checks](docs/checks.md).

## Usage

Searches report each source as successful, partial, failed, or canceled. A failed
or partial source returns a nonzero exit status while retaining the jobs already
found. Diagnostics go to stderr. `-pages` must be positive. `-json` emits version 1
JSON Lines: cumulative jobs per source followed by a final outcome. Only a final
`success` permits retirement for covered companies, excluding named missing-board
warnings. Greenhouse/Lever/Ashby HTTP 404 boards are configuration warnings rather than
request failures; their companies' saved jobs must be retained. More than half of
attempted boards returning 404 makes the source incomplete (all missing is failed).
Other errors still fail coverage. The stream includes optional `warnings` records
with `code`, `board` and `company`; consumers must honor them before retiring jobs.
The tracker implements this preservation. Removed boards are explicit `board_removed` coverage exclusions, preserving their companies' saved jobs without requesting them. See [company-board maintenance](docs/company-boards.md).
Interrupted searches retain the
last emitted partial jobs; consumers must not treat a missing final event as success.
```bash
salarysleuth [-description job_characteristic] [-city location] [-title title_keyword] [-pages num_pages] 
             [-source source_name] [-remote] [-internships] [-top-pay] [-top-paying-companies]
             [-table] [-no-levels] [-proxy proxy_url] [-debug] [-examples] [-silence | -nobanner] [-help]
```

## Options
* `-description job_characteristic` - Job characteristic or keyword to search for in the job description
* `-city location` - LinkedIn only; requires `-source linkedin`. Other sources reject this option before searching.
* `-title title_keyword` - Optional: Keyword to search for in job titles
* `-pages num_pages` - Number of pages for page-based sources (default: 10); Greenhouse/Lever/Ashby scan their configured company lists.
* `-source source_name` - Source to scrape (linkedin, greenhouse, lever, ashby, monster, indeed). Default: LinkedIn, Greenhouse, Lever and Ashby.
* `-json` - Versioned per-source JSON Lines with cumulative jobs and final coverage status.
* `-remote` - Only show remote positions (includes jobs with "remote", "work from home", or "United States" location)
* `-internships` - Only show jobs with "intern" or "internship" in the title
* `-top-pay` - Only show jobs from companies listed in levels.fyi's top paying companies list
* `-top-paying-companies` - Show the list of top paying companies from levels.fyi
* `-table` - Show results in table format (only jobs with Levels.fyi data)
* `-no-levels` - Skip fetching salary data from Levels.fyi
* `-proxy proxy_url` - Explicit HTTP(S) or SOCKS5 proxy for job-board requests; invalid URLs fail clearly.
* `-debug` - Enable debug mode with verbose output
* `-examples` - Display usage examples for the tool
* `-silence` or `-nobanner` - Silence the banner
* `-help` - Displays the help menu

## Examples
- Search for remote jobs across the United States that mention "OSCP" in the job description:
```bash
salarysleuth -description "OSCP" -remote
```

- Search only for internships that include "Software Engineer" in the title:
```bash
salarysleuth -description "Software Engineer" -internships
```

- Search for jobs in "San Francisco, CA" that mention "Metasploit" in the description, and silence the banner:
```bash
salarysleuth -description "Metasploit" -city "San Francisco, CA" -source linkedin -silence
```

- Search for jobs at top paying tech companies that mention "Python":
```bash
salarysleuth -description "Python" -top-pay
```

- Display the list of top paying companies according to levels.fyi:
```bash
salarysleuth -top-paying-companies
```

- Search for "Software Engineer" jobs across multiple pages with a proxy:
```bash
salarysleuth -description "Software Engineer" -pages 3 -proxy http://localhost:8080
```

- Search for jobs on Indeed and display results in table format:
```bash
salarysleuth -description "DevOps" -source indeed -table
```

- Display usage examples for the tool:
```bash
salarysleuth -examples
```

### Docker
```bash
docker build -t salarysleuth .
docker run --rm salarysleuth -help
```

![Alt Text](https://github.com/fr4nk3nst1ner/salarysleuth/blob/main/resources/salarysleuth_3.gif)

## Requirements
* Go 1.26.0 is the dependency compatibility minimum. Use a current patched Go release (checked with Go 1.27.5, also used for release builds and Docker images); vendored dependencies are included.

## Installation
```bash
git clone https://github.com/fr4nk3nst1ner/salarysleuth.git
cd salarysleuth
go build -mod=vendor -o salarysleuth ./cmd/salarysleuth
./salarysleuth -help
```

## Connections

HTTPS certificates are verified against the system trust store, including with
an explicit proxy. There is no insecure fallback. Requests advertise gzip only;
unsupported or combined response encodings produce an error.

Use an absolute proxy URL, for example `-proxy http://127.0.0.1:8080`.
HTTP, HTTPS, SOCKS5 and SOCKS5h proxies are accepted; keep proxy credentials out of
shared command history. The flag routes job-board requests; salary lookups use
their own standard HTTP client. `-no-levels` disables those lookups.
An intercepting proxy needs its intended CA installed in the OS/container trust
store. Go 1.27 supports an explicit PEM trust bundle via `SSL_CERT_FILE`,
including on macOS; see [Go's trust-store documentation](https://pkg.go.dev/crypto/x509#SystemCertPool)
for runtime differences. Configure trust explicitly instead of disabling
certificate checks. For a custom container CA, build/mount the intended trust
bundle while retaining the public roots you need.

To send each LinkedIn request from a different address, set `SOCKS_PROXY_HOST`
(`host:port`), `SOCKS_PROXY_USERNAME` and `SOCKS_PROXY_PASSWORD`, for a SOCKS5
proxy whose name has several addresses. The tracker reads them from
`jobtracker/.env`. A refused request is tried from up to three more addresses,
and addresses that refuse or don't answer rest for a few minutes. If no proxy
works, requests go out directly. Company boards are always read directly, since
they are fast that way.

To trace web requests, searches, scans and LinkedIn requests, set
`OTEL_EXPORTER_OTLP_ENDPOINT` (for example `http://jaeger:4318`). Spans hold
routes, timings, statuses, job counts and the proxy address used. They never
hold search words, account names, visitor addresses or logins. `-proxy` takes precedence.

Title and internship filters apply independently of `-remote` on every source,
including partial streamed results. City searches require LinkedIn explicitly.
The tool makes external requests when you search; `-help` and `-examples`
only show usage.

## Security checks

CI runs govulncheck v1.11.0 separately for each Go module. A clean scan is green;
reachable vulnerability findings fail with a "Vulnerabilities found" annotation.
A scanner crash, missing executable, install failure, or database error fails the
job. "Scan incomplete" means the result is unknown and needs attention. Neither
case is allowed to pass silently, and both modules run independently of the Go checks.
To run the same scan locally after installing that pinned govulncheck version:

```bash
bash scripts/check-vulnerabilities.sh .
bash scripts/check-vulnerabilities.sh jobtracker
```

The script uses text output: govulncheck's JSON/SARIF modes return success even
when they report findings. Exit 0 means clean, exit 3 means findings in this
pinned version, and other nonzero exits mean the scan did not complete.
See [govulncheck's exit-code documentation](https://pkg.go.dev/golang.org/x/vuln/cmd/govulncheck#hdr-Exit_codes)
and the [pinned scanner's exit definitions](https://go.googlesource.com/vuln/+/refs/tags/v1.11.0/internal/scan/errors.go).

## To Do

- [x] Return job titles in search results
- [x] Create flag to return only remote jobs
- [x] Add `-internships` flag to return only internships
- [x] Add `-top-paying-companies` flag to show top paying companies from levels.fyi
- [x] Add `-table` flag to display results in table format
- [x] Support multiple job sources (LinkedIn, Greenhouse, Lever, Ashby, Monster, Indeed)
- [x] Add `-examples` flag to display usage examples
- [x] Improve remote job detection to include jobs with "United States" location
- [ ] Add jobs.smartrecruiters.com and builtin.com as sources for more job returns
- [ ] Optimize speed and make searches take less time, particularly for higher page searches
- [ ] Finish search engine implementation
- [ ] Fix some misc error handling bugs
- [ ] Extend features to other pre-auth job search engines
- [ ] Add in capability of retrieving median salary for non-SWE (i.e., software engineering manager)

## Disclaimer
This program is for educational and informational purposes only. The salary information provided is not guaranteed to be accurate or up-to-date.

