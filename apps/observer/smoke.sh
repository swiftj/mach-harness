#!/bin/sh
# Smoke-test a built mach-observer: start it on a throwaway project on a free port, open the
# one-time link, read the session and a few endpoints through the cookie, check the CSP, that a
# POST is refused on a read route and a write without this host's Origin and the CSRF token is
# refused, then stop it and require a clean exit. When this binary finds MACH's program mach (built in
# MACH's repository at apps/mach/bin/mach) "Needs you" is read through it; MACH_FACTORY_NO_START keeps any
# supervisor from starting. It needs curl and jq.
#   Usage: smoke.sh <path to mach-observer>
set -eu
BIN=$1
WORK=$(mktemp -d)
PID=""
cleanup() {
    [ -n "$PID" ] && kill "$PID" 2>/dev/null || true
    rm -rf "$WORK"
}
trap cleanup EXIT INT TERM

mkdir -p "$WORK/project/.factory/intake" "$WORK/project/.factory/worktrees"
git init -q "$WORK/project"
MACH_FACTORY_NO_START=1 "$BIN" --project "$WORK/project" >"$WORK/log" 2>&1 &
PID=$!
LINK=""
for _ in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20; do
    LINK=$(sed -n 's/^Open: //p' "$WORK/log" | head -1)
    [ -n "$LINK" ] && break
    kill -0 "$PID" 2>/dev/null || { echo "smoke: the observer stopped:" >&2; cat "$WORK/log" >&2; exit 1; }
    sleep 0.5
done
[ -n "$LINK" ] || { echo "smoke: no link was printed:" >&2; cat "$WORK/log" >&2; exit 1; }
ORIGIN=${LINK%%/\?*}
case "$ORIGIN" in http://127.0.0.1:*) ;; *) echo "smoke: not a loopback address: $ORIGIN" >&2; exit 1 ;; esac

JAR="$WORK/cookies"
PAGE=$(curl -fsS -L -c "$JAR" -b "$JAR" "$LINK")
echo "$PAGE" | grep -q 'id="root"' || { echo "smoke: the page is not the app (or its placeholder)" >&2; exit 1; }
curl -fsS -D "$WORK/headers" -o /dev/null -b "$JAR" "$ORIGIN/"
grep -qi "^content-security-policy: default-src 'none'" "$WORK/headers" || { echo "smoke: no CSP on the page" >&2; exit 1; }

# The app loads under the CSP: every script and stylesheet index.html names is same-origin,
# served with its type and the CSP, and no source map is in the binary.
printf '%s' "$PAGE" > "$WORK/page"
if grep -oE '<script[^>]*>[^<]*' "$WORK/page" | grep -v 'src=' | grep -qE '>[[:space:]]*[^[:space:]]'; then
    echo "smoke: index.html has an inline script" >&2; exit 1
fi
if grep -q 'style="' "$WORK/page"; then
    echo "smoke: index.html has an inline style attribute" >&2; exit 1
fi
ASSETS=$( (grep -oE '<script[^>]+src="[^"]+"' "$WORK/page" | sed -E 's/.*src="([^"]+)"/\1/'
    grep -oE '<link[^>]+>' "$WORK/page" | grep -E 'rel="(stylesheet|modulepreload)"' | sed -nE 's/.*href="([^"]+)".*/\1/p') | sort -u)
for asset in $ASSETS; do
    case "$asset" in //*|[!/]*) echo "smoke: index.html loads $asset, which is not same-origin" >&2; exit 1 ;; esac
done
for asset in $ASSETS; do
    curl -fsS -D "$WORK/ah" -o /dev/null -b "$JAR" "$ORIGIN$asset" || { echo "smoke: $asset was not served" >&2; exit 1; }
    case "$asset" in
        *.js) grep -qi '^content-type: text/javascript' "$WORK/ah" || { echo "smoke: $asset is not served as JavaScript" >&2; exit 1; } ;;
        *.css) grep -qi '^content-type: text/css' "$WORK/ah" || { echo "smoke: $asset is not served as CSS" >&2; exit 1; } ;;
    esac
    grep -qi "^content-security-policy: default-src 'none'" "$WORK/ah" || { echo "smoke: $asset has no CSP" >&2; exit 1; }
    code=$(curl -s -o /dev/null -w '%{http_code}' -b "$JAR" "$ORIGIN$asset.map")
    [ "$code" = 404 ] || { echo "smoke: a source map is served for $asset ($code)" >&2; exit 1; }
done

check() { # check <path> <jq condition on the reply's data>
    curl -fsS -b "$JAR" "$ORIGIN$1" > "$WORK/reply"
    jq -e ".ok == true and (.data | $2)" "$WORK/reply" >/dev/null ||
        { echo "smoke: $1 did not answer as expected ($2):" >&2; cat "$WORK/reply" >&2; exit 1; }
}
check /api/v1/session '(has("read_only") | not) and (.csrf_token | length) > 40 and .versions.event.schema == 3 and .capabilities.execution == false and (.capabilities.decisions | type) == "boolean"'
check /api/v1/health '(.status == "ok" or .status == "degraded") and has("freshness")'
check "/api/v1/events?schema=3&limit=5" 'has("events") and has("next")'
check "/api/v1/history?limit=5" 'has("events") and has("complete") and has("capped")'
check /api/v1/series 'has("buckets") and has("complete")'
check "/api/v1/spans?limit=5" 'has("items") and has("truncated")'
check /api/v1/concurrency 'has("buckets") and all(.limits[]; has("applies_to"))'
check "/api/v1/marks?limit=5" 'has("items") and has("kinds")'
check /api/v1/snapshot 'has("cursor") and has("state")'
check /api/v1/factory/status '.factory_present == true'
check /api/v1/analytics/metrics '(.metrics | length) > 40'

code=$(curl -s -o /dev/null -w '%{http_code}' -b "$JAR" -X POST "$ORIGIN/api/v1/health")
[ "$code" = 405 ] || { echo "smoke: a POST was answered $code, not 405" >&2; exit 1; }
for write in /api/v1/factory/stop /api/v1/needs/T-1/retry; do
    code=$(curl -s -o /dev/null -w '%{http_code}' -b "$JAR" -X POST -H 'Content-Type: application/json' --data '{}' "$ORIGIN$write")
    [ "$code" = 403 ] || { echo "smoke: a write without Origin and CSRF was answered $code, not 403" >&2; exit 1; }
done
code=$(curl -s -o /dev/null -w '%{http_code}' -b "$JAR" "$ORIGIN/api/v1/needs")
case "$code" in 200|409|502|503) ;; *) echo "smoke: /api/v1/needs was answered $code" >&2; exit 1 ;; esac
code=$(curl -s -o /dev/null -w '%{http_code}' -b "$JAR" "$ORIGIN/api/v1/events?schema=2")
[ "$code" = 400 ] || { echo "smoke: schema 2 was answered $code, not 400" >&2; exit 1; }
code=$(curl -s -o /dev/null -w '%{http_code}' "$ORIGIN/api/v1/health")
[ "$code" = 401 ] || { echo "smoke: no cookie was answered $code, not 401" >&2; exit 1; }
[ -f "$WORK/project/.factory/local/observer/link" ] || { echo "smoke: no next link was saved" >&2; exit 1; }

kill -TERM "$PID"
STATUS=0
wait "$PID" || STATUS=$?
PID=""
[ "$STATUS" = 0 ] || { echo "smoke: the observer exited $STATUS" >&2; cat "$WORK/log" >&2; exit 1; }
[ ! -f "$WORK/project/.factory/local/observer/link" ] || { echo "smoke: the link file outlived the observer" >&2; exit 1; }
echo "smoke: ok ($(basename "$BIN"): page and $(echo $ASSETS | wc -w | tr -d ' ') assets under the CSP, no source maps, session, events, history, series, spans, concurrency, marks, snapshot, status, metrics, needs, writes refused without Origin and CSRF on $ORIGIN)"
