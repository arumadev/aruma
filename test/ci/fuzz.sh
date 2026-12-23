#!/usr/bin/env bash
# Runs every fuzz target of the root module for a while each, one after the other. `go test`
# alone replays their corpora only; this looks for new input. A failure leaves the input under the
# package's testdata/fuzz: commit it with the fix.
#
#   test/ci/fuzz.sh [seconds per target, default 60] [shard/shards, for example 2/3]
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"
seconds=${1:-60}
shard=${2:-1/1}
n=0
status=0
while IFS=: read -r file target; do
  n=$((n + 1))
  [[ $((n % ${shard#*/})) -eq $((${shard%/*} % ${shard#*/})) ]] || continue
  echo "== $target ($(dirname "$file"))"
  go test "./$(dirname "$file")" -run '^$' -fuzz "^$target\$" -fuzztime "${seconds}s" || status=1
done < <(git grep -oE '^func Fuzz\w+' -- '*_test.go' ':!sdk/' ':!test/smoke/' | sed 's/func //' | sort)
exit $status
