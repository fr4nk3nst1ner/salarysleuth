# Company board maintenance

On 2026-12-28 UTC, one public API request per reported candidate returned HTTP
404 for all 22 boards below. No redirects, retries, full searches or alternate
slug discovery were used. Greenhouse used its small board metadata endpoint,
`https://boards-api.greenhouse.io/v1/boards/<slug>`; Lever used
`https://api.lever.co/v0/postings/<slug>?mode=json&limit=1`.

Removed from active Greenhouse requests: doordash, notion, canva, snap, square,
rippling, hashicorp, confluent, snowflake, dbt, miro, loom, zapier, monday,
clickup, linear, retool, framer.

Removed from active Lever requests: secureframe, threatconnect, plaid, color.

These results establish only that these configured API addresses were missing at
the check time. They do not establish that a company stopped hiring or identify
its replacement hiring platform. No new source or guessed replacement was added.
Check a company's current careers page separately before proposing future support.

The CLI emits `board_removed` coverage exclusions with each old board's company
display name. They make no network request, do not count as failed/missing live
boards and do not degrade an otherwise successful source. The tracker shows
“no longer tracked” and conservatively retains those companies' saved listings.
Removing a board must not be mistaken for proof that its jobs closed. Existing
unnamed legacy listings remain protected too. Live boards still use the separate
`board_not_found` warning and majority-404 safeguard.

Upgrade CLI and tracker together: older trackers reject unknown warning codes
as incomplete coverage, preserving jobs rather than silently accepting it.

On 2026-12-29 Ashby was added as a source. Notion, Snowflake, Zapier, ClickUp,
Linear and Plaid publish there now, so they are no longer coverage exclusions and
their old Greenhouse and Lever listings can retire. Ramp moved from Greenhouse to
Ashby too. Ashby's public feed is
`https://api.ashbyhq.com/posting-api/job-board/<slug>?includeCompensation=true`.

Later that day 47 boards were added by trying the names of companies whose jobs
the tracker knew only from LinkedIn. Each lists a job title the same company had
on LinkedIn. Jobgether was left out because it reposts other companies' jobs.

Two systems were checked and not added. SmartRecruiters' `robots.txt` allows only
LinkedIn, and its API policy prohibits scraping. Workday refuses automated
requests with HTTP 429 and then a browser check. Neither should be worked around.
