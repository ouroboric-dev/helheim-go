#!/bin/bash
# Rung 5 of the ladder for a Go leaf: the tests that need the services the sandbox starts beside this
# container. It asks each service of the realm's needs before it runs a test: Postgres (host postgres, port
# 5432, unless YGG_DB_HOST and YGG_DB_PORT say otherwise; YGG_DB_WAIT seconds, 60 by default) and the store
# (YGG_S3_ENDPOINT, http://s3:8333 by default; YGG_S3_WAIT seconds, 60 by default). Then it runs the tests
# behind the integration tag. When that run fails it asks each service again (YGG_SERVICE_RECHECK seconds, 5
# by default). The database has no password: the sandbox starts it for this run alone, on a network with no
# route out.
# A service that does not answer, before the tests or after a failed run, is the one failure of the result,
# of the kind service, and it names the service (spec 9.5): the tests' failures of that run stay in the log
# and are not reported, because a test that had no service proves nothing about the work.
set -euo pipefail
# The tools are found in the image's root-owned folders only, never in one the agent can write (/go/bin).
export PATH="${YGG_CHECKS_PATH:-/usr/local/go/bin:/usr/local/bin:/usr/bin:/bin}"
# shellcheck source-path=SCRIPTDIR source=lib/result.sh
. "$(dirname "$0")/lib/result.sh"
ygg_start integration
# The module cache is kept between runs and the agent can write it. A dependency edited there (an init that
# exits 0 makes a failing test report ok) is caught: the cache must match go.sum, which the diff shows.
{ go mod download && go mod verify; } >/dev/null 2>&1 || {
  ygg_stage none policy "the module cache does not match go.sum, a dependency in it was changed"
  echo "the module cache does not match go.sum, a dependency in it was changed:"
  go mod verify 2>&1 || go mod download 2>&1 || true
  exit 1
}
# answers HOST PORT SECONDS: a connection to HOST:PORT opens within SECONDS. The name is looked up at each try,
# and a try that hangs is cut after 3 seconds.
answers() {
  local host="$1" port="$2" deadline=$((SECONDS + $3))
  while [ "$SECONDS" -lt "$deadline" ]; do
    # shellcheck disable=SC2016 # the inner shell expands $0 and $1, its arguments
    if timeout 3 bash -c 'exec 3<>"/dev/tcp/$0/$1"' "$host" "$port" 2>/dev/null; then return 0; fi
    sleep 1
  done
  return 1
}

# asked SECONDS-FOR-POSTGRES SECONDS-FOR-THE-STORE WHEN: asks each service. The first that does not answer is
# staged as the result's one failure, of the kind service, and the function fails.
asked() {
  local i wait_s
  local -a waits=("$1" "$2")
  for i in 0 1; do
    wait_s="${waits[$i]}"
    if ! answers "${hosts[$i]}" "${ports[$i]}" "$wait_s"; then
      ygg_stage none service "${services[$i]} at ${hosts[$i]}:${ports[$i]} did not answer in ${wait_s}s, $3"
      echo "integration: ${services[$i]} at ${hosts[$i]}:${ports[$i]} did not answer in ${wait_s}s, $3"
      return 1
    fi
  done
}

host="${YGG_DB_HOST:-postgres}" port="${YGG_DB_PORT:-5432}"
export YGG_S3_ENDPOINT="${YGG_S3_ENDPOINT:-http://s3:8333}"
if [[ "$YGG_S3_ENDPOINT" =~ ^(https?)://([^/:]+)(:([0-9]+))?(/.*)?$ ]]; then
  s3_host="${BASH_REMATCH[2]}" s3_port="${BASH_REMATCH[4]}"
  if [ -z "$s3_port" ]; then
    s3_port=80
    [ "${BASH_REMATCH[1]}" != https ] || s3_port=443
  fi
else
  ygg_stage none build "integration: YGG_S3_ENDPOINT is not http://host:port: $YGG_S3_ENDPOINT"
  echo "integration: YGG_S3_ENDPOINT is not http://host:port: $YGG_S3_ENDPOINT"
  exit 1
fi
# The services by the names of the realm's needs (pack.yaml), in the order they are asked.
services=(postgres s3) hosts=("$host" "$s3_host") ports=("$port" "$s3_port")
recheck="${YGG_SERVICE_RECHECK:-5}"

asked "${YGG_DB_WAIT:-60}" "${YGG_S3_WAIT:-60}" "before the tests" || exit 1
export YGG_DATABASE_URL="postgres://postgres@$host:$port/app?sslmode=disable"
rc=0
if ygg_typed; then
  go test -race -count=1 -tags integration -json ./... >"$YGG_TMP/test.json" || rc=$?
  ygg_render_test_json "$YGG_TMP/test.json"
  ygg_tool_stage go-test-json build "go test wrote no report; see the log" "$YGG_TMP/test.json"
else
  go test -race -count=1 -tags integration ./... || rc=$?
fi
# A failed run with a service that no longer answers is that service's failure, not the tests'.
[ "$rc" -eq 0 ] || asked "$recheck" "$recheck" "after a failed test run" || true
exit "$rc"
