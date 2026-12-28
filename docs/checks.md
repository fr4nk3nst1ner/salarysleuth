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

The separate **Vulnerability report (advisory)** job pins govulncheck v1.1.4 and
scans both modules against Go's vulnerability database. It is intentionally
nonblocking: findings and scanner/database errors are visible in step logs and
the job summary, while neither can hide a failed build/test/race job. Review the
reports rather than interpreting a successful overall check as vulnerability-free.
Promoting it to a required gate and dependency remediation need a maintained
baseline. The workflow only grants `contents: read`, persists no checkout
credentials, uses no project secrets, and publishes nothing.

The existing tag/release workflows are unchanged. Proposed follow-up: release the
triggering reviewed tag exactly once, use immutable image tags/checksums and
explicit release permissions. Changing release-tag semantics needs the person's
decision and is outside Phase 2.
