#!/bin/bash
# The acceptance check of a Go API leaf (change 2026-12-17-go-only-accept, spec §9.5), run by a pointer move on the
# acceptance stack, at the root of the project's snapshot, with the services the sandbox starts beside it. Every leaf the
# project lists in .gitmodules whose folder holds an openapi.yaml (YGG_API_DIR names one leaf instead) is built
# (`go build ./cmd/api`), started with the names of the runtime (Postgres, the store) on YGG_API_PORT (8080 by default)
# and called by ygg-probe, which calls every operation of the leaf's contract on that port and fails an operation that
# gets an answer the contract does not declare, or the answer of a path with no route. In a run with a binding contract
# Odin gives the operations built so far in YGG_OPERATIONS, and only those are called. It is the check of a product with
# no web leaf, and a product with one repeats it nearer the API than midgard-react's own run (that one calls through
# the web server).
# The services are asked as go-integration.sh asks them: Postgres at YGG_DB_HOST:YGG_DB_PORT (postgres:5432) and the
# store at YGG_S3_ENDPOINT (http://s3:8333), each for YGG_ACCEPT_WAIT seconds (60 by default), and one that does not
# answer is the one failure of the result, of the kind service. It fails closed: no .gitmodules, a listed path that
# leaves the snapshot, no listed leaf with an openapi.yaml, a contract with no operation, or an API that does not
# answer on its port is a failure, never a pass that checked nothing.
set -euo pipefail
# The tools are found in the image's root-owned folders only, never in one the agent can write (/go/bin).
export PATH="${YGG_CHECKS_PATH:-/usr/local/go/bin:/usr/local/bin:/usr/bin:/bin}"
# Each leaf is a Go module of its own, pinned by version by its siblings: a go.work above it changes nothing.
export GOWORK=off
# shellcheck source-path=SCRIPTDIR source=lib/result.sh
. "$(dirname "$0")/lib/result.sh"
ygg_start accept

port="${YGG_API_PORT:-8080}" wait_s="${YGG_ACCEPT_WAIT:-60}"
db_host="${YGG_DB_HOST:-postgres}" db_port="${YGG_DB_PORT:-5432}"
s3_endpoint="${YGG_S3_ENDPOINT:-http://s3:8333}" s3_bucket=ygg-store
pid=""

stop_api() {
  if [ -n "$pid" ]; then kill "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true; pid=""; fi
}
# The API stops first, then the result is made from the script's own exit code: ygg_exit reads it from $?.
on_exit() {
  local rc=$?
  set +e
  stop_api
  (exit "$rc")
  ygg_exit
}
trap on_exit EXIT

refuse() { # kind message
  ygg_stage none "$1" "accept: $2"
  echo "accept: $2"
  exit 1
}

# answers HOST PORT SECONDS: a connection to HOST:PORT opens within SECONDS, each try cut after 3 seconds.
answers() {
  local host="$1" p="$2" deadline=$((SECONDS + $3))
  while [ "$SECONDS" -lt "$deadline" ]; do
    # shellcheck disable=SC2016 # the inner shell expands $0 and $1, its arguments
    if timeout 3 bash -c 'exec 3<>"/dev/tcp/$0/$1"' "$host" "$p" 2>/dev/null; then return 0; fi
    sleep 1
  done
  return 1
}

first_error() { # the first line of a log that is an error, not go's download notes
  grep -v -e '^#' -e '^go: downloading ' -e '^[[:space:]]*$' "$1" | head -n 1 | cut -c 1-1000
}

# The leaves: YGG_API_DIR, or each listed leaf with a contract.
leaves=()
if [ -n "${YGG_API_DIR:-}" ]; then
  [ -f "$YGG_API_DIR/openapi.yaml" ] || refuse build "$YGG_API_DIR has no openapi.yaml, and an API leaf owns its contract"
  leaves=("$YGG_API_DIR")
else
  [ -f .gitmodules ] || refuse build "the snapshot has no .gitmodules, so it lists no leaf to start"
  listed="$YGG_TMP/paths"
  # git config exits 1 when no key matches (a .gitmodules that lists no path), and higher when it cannot read the file.
  rc=0
  git config -f .gitmodules --get-regexp '\.path$' >"$listed" || rc=$?
  [ "$rc" -le 1 ] || refuse build "git could not read the leaf paths of .gitmodules (exit $rc)"
  root="$(pwd -P)"
  while read -r _ path; do
    # A listed path is a folder of the snapshot: not absolute, and no part of it is "..".
    case "/$path/" in
      //* | */../*) refuse policy ".gitmodules lists $path, a path outside the snapshot" ;;
    esac
    [ -f "$path/openapi.yaml" ] || continue
    real="$(cd "$path" && pwd -P)"
    case "$real/" in
      "$root"/*) ;;
      *) refuse policy "$path leads outside the snapshot, to $real" ;;
    esac
    leaves+=("$path")
  done <"$listed"
  [ "${#leaves[@]}" -gt 0 ] || refuse build "no API leaf: no listed leaf holds an openapi.yaml, so there is nothing to call"
fi

if (exec 3<>"/dev/tcp/127.0.0.1/$port") 2>/dev/null; then
  refuse other "port $port is already in use; a server of an earlier run may still be up"
fi

# The services come first, once: the leaves of one product share them.
host="${s3_endpoint#*://}"
host="${host%%/*}"
s3_host="${host%%:*}" s3_port=80
[[ "$host" != *:* ]] || s3_port="${host##*:}"
[ "${s3_endpoint%%://*}" != https ] || [[ "$host" == *:* ]] || s3_port=443
for service in "postgres $db_host $db_port" "s3 $s3_host $s3_port"; do
  read -r name h p <<<"$service"
  answers "$h" "$p" "$wait_s" || refuse service "$name at $h:$p did not answer in ${wait_s}s, before the API was started"
done

count=0
for leaf in "${leaves[@]}"; do
  echo "== $leaf"
  log="$YGG_TMP/build.log"
  ygg_stage none build "accept: $leaf: go build of ./cmd/api failed"
  if ! (cd "$leaf" && go build -o "$YGG_TMP/api" ./cmd/api) >"$log" 2>&1; then
    cat "$log"
    refuse build "$leaf: go build of ./cmd/api failed: $(first_error "$log")"
  fi
  mkdir -p "$YGG_TMP/data"
  # The sandbox's store has no identity file and accepts any key: the pair is a fixed dummy one.
  (cd "$leaf" && exec env PORT="$port" HOST=127.0.0.1 DATABASE_URL="postgres://postgres@$db_host:$db_port/app?sslmode=disable" DATA_DIR="$YGG_TMP/data" \
    S3_ENDPOINT="$s3_endpoint" S3_REGION=us-east-1 S3_BUCKET="$s3_bucket" S3_ACCESS_KEY_ID=ygg-accept S3_SECRET_ACCESS_KEY=ygg-accept-secret \
    "$YGG_TMP/api") >"$YGG_TMP/api.log" 2>&1 &
  pid=$!
  if ! answers 127.0.0.1 "$port" "$wait_s"; then
    tail -n 15 "$YGG_TMP/api.log" || true
    refuse other "$leaf: the API did not answer on port $port in ${wait_s}s: $(tail -n 1 "$YGG_TMP/api.log" 2>/dev/null || true)"
  fi
  echo "== call every operation of $leaf/openapi.yaml"
  args=(-spec "$leaf/openapi.yaml" -base "http://127.0.0.1:$port")
  [ -z "${YGG_OPERATIONS:-}" ] || args+=(-operations "$YGG_OPERATIONS")
  rc=0
  ygg-probe "${args[@]}" >"$YGG_TMP/probe.txt" 2>&1 || rc=$?
  cat "$YGG_TMP/probe.txt"
  if [ "$rc" -ne 0 ]; then
    pairs=()
    while IFS= read -r line; do
      [[ "$line" == probe:* ]] && pairs+=(test "$leaf: ${line#probe: }")
    done <"$YGG_TMP/probe.txt"
    [ "${#pairs[@]}" -gt 0 ] || pairs=(test "$leaf: ygg-probe failed with exit $rc")
    ygg_stage none "${pairs[@]}"
    echo "accept: $((${#pairs[@]} / 2)) problem(s) in $leaf"
    exit 1
  fi
  stop_api
  count=$((count + 1))
done
echo "accept: ${count} API leaf(s) answered every operation of their contract"
