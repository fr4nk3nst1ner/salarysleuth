# Product checks

`Product checks` runs on pull requests and pushes to `main`. Both modules build,
vet, test and run the race detector separately, using Go's current stable release.
The root job also checks Go files changed since the PR base or previous main tip.
Vendored files are excluded; unrelated legacy formatting is left alone. Locally,
run `bash scripts/check-format.sh <base-commit>` after committing a candidate, plus
`go build ./...`, `go vet ./...`, `go test -count=1 ./...` and
`go test -race -count=1 ./...` in the root and `jobtracker` directories. Node must
be available to execute the tracker JavaScript tests (it is included on the hosted
Ubuntu runner); a local Go test skip is not browser or JavaScript validation.

Two **Smoke test** jobs use made-up data and run no live searches. The Docker one
builds the supplied Compose setup and checks its health, sign-in, data across a
replaced container, and backup/restore; with Docker installed you can run
`bash scripts/smoke-docker.sh` locally (port 9090 must be free). The cron one
installs the real entry and waits for cron to run it. It changes the crontab, so
it refuses to run outside CI.

The separate **Vulnerability scan** jobs run a pinned govulncheck on each module.
Findings fail with "Vulnerabilities found"; a crash, failed install or database
error fails as "Vulnerability scan failed", meaning the result is unknown. A newly
published vulnerability can turn a scan red without a code change. The build and
test jobs are unaffected. See [security checks](../readme.md#security-checks).

The workflow only grants `contents: read`, persists no checkout
credentials, uses no project secrets, and publishes nothing.

The existing tag/release workflows are unchanged. Proposed follow-up: release the
triggering reviewed tag exactly once, use immutable image tags/checksums and
explicit release permissions. Changing release-tag semantics needs the person's
decision and is outside Phase 2.
