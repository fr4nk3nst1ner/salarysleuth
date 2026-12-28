#!/usr/bin/env bash
set -euo pipefail

# Use text mode: JSON/SARIF modes return zero even when vulnerabilities are found.
# Pinned govulncheck v1.11.0 returns 3 for findings and other nonzero codes for errors.
module=${1:-.}
cd -- "$module"
status=0
govulncheck ./... || status=$?
case "$status" in
    0)
        result='Clean: no reachable vulnerabilities found'
        ;;
    3)
        result='Vulnerabilities found: review the findings above'
        printf '::error title=Vulnerabilities found::%s (exit %s)\n' "$module" "$status"
        ;;
    *)
        result='Scan incomplete: scanner, installation, or database error; no clean result'
        printf '::error title=Vulnerability scan failed::%s (exit %s); see scanner diagnostics above\n' "$module" "$status"
        ;;
esac
printf '%s: %s (exit %s)\n' "$module" "$result" "$status"
if [[ -n "${GITHUB_STEP_SUMMARY:-}" ]]; then
    printf '### govulncheck (%s)\n\n%s (exit %s).\n' "$module" "$result" "$status" >> "$GITHUB_STEP_SUMMARY"
fi
exit "$status"
