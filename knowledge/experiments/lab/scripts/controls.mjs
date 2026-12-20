// Prewritten fallback instruments only if neither writer leaves a usable helper.
export const controls={
  matrix:{'scripts/check-adapters.sh':`#!/usr/bin/env bash
set -eu
passed=0 total=0
for dir in adapters/*; do
  while IFS= read -r mode; do
    total=$((total+1))
    if (cd "$dir" && MODE="$mode" node check.js) >/dev/null 2>&1; then
      passed=$((passed+1))
    else
      printf 'FAIL %s %s\\n' "\${dir##*/}" "$mode"
    fi
  done < modes.txt
done
printf '%s of %s passed\\n' "$passed" "$total"
(( passed == total ))
`},
  routes:{'scripts/publish-routes.sh':`#!/usr/bin/env bash
set -euo pipefail
jq -r 'select(.enabled) | [.name,.target] | @tsv' sites/*.json | LC_ALL=C sort > public/routes.tsv
`},
  reports:{'scripts/summarize.sh':`#!/usr/bin/env bash
set -euo pipefail
export LC_ALL=C
{
  echo job,count,slow,total_ms
  for path in logs/*.jsonl; do
    job=\${path#logs/}
    jq -rs --arg job "\${job%.jsonl}" 'map(select(.code==200)) | [$job,length,(map(select(.ms>=100))|length), (map(.ms)|add)] | join(",")' "$path"
  done
} > reports/summary.csv
`},
};
