#!/usr/bin/env bash
set -euo pipefail

# Diff from a PR base or the previous main tip; never include vendored code.
base=${1:-HEAD^}
if [[ -z "$base" || "$base" =~ ^0+$ ]]; then
    base=$(git hash-object -t tree /dev/null)
else
    base=$(git rev-parse --verify --end-of-options "$base^{commit}")
fi
failed=0
files=$(mktemp)
trap 'rm -f "$files"' EXIT
git diff --name-only --diff-filter=ACMR -z "$base" HEAD -- '*.go' ':!vendor/**' ':!jobtracker/vendor/**' > "$files"
while IFS= read -r -d '' file; do
    if [[ -f "$file" ]]; then
        output=$(gofmt -l "$file")
        if [[ -n "$output" ]]; then
            printf 'Run gofmt on: %s\n' "$file" >&2
            failed=1
        fi
    fi
done < "$files"
exit "$failed"
