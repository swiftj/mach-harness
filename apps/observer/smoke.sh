#!/bin/sh
# Smoke-test a built mach-observer: start it on a throwaway project on a free port, open the
# one-time link, read the session and a few endpoints through the cookie, check the CSP, that a
# POST is refused on a read route and a write without this host's Origin and the CSRF token is
# refused, then stop it and require a clean exit. When this binary finds MACH's program mach (built in
# MACH's repository at apps/mach/bin/mach) "Needs you" is read through it; MACH_FACTORY_NO_START keeps any supervisor from starting.   Usage: smoke.sh <path to mach-observer>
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
ASSETS=$(echo "$PAGE" | python3 -c "
import re, sys
html = sys.stdin.read()
assert not re.search(r'<script(?![^>]*\\bsrc=)[^>]*>\\s*\\S', html), 'an inline script'
assert 'style=\"' not in html, 'an inline style attribute'
refs = re.findall(r'<script[^>]+src=\"([^\"]+)\"', html) + re.findall(r'<link[^>]+rel=\"(?:stylesheet|modulepreload)\"[^>]+href=\"([^\"]+)\"', html) + re.findall(r'<link[^>]+href=\"([^\"]+)\"[^>]+rel=\"(?:stylesheet|modulepreload)\"', html)
for r in refs:
    assert r.startswith('/') and not r.startswith('//'), 'not same-origin: ' + r
print(' '.join(sorted(set(refs))))
") || { echo "smoke: index.html does not load under the CSP" >&2; exit 1; }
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

check() { # check <path> <python assertion on d>
    curl -fsS -b "$JAR" "$ORIGIN$1" | python3 -c "import json,sys; d=json.load(sys.stdin); assert d['ok'], d; d=d['data']; assert $2, d"
}
check /api/v1/session "'read_only' not in d and len(d['csrf_token']) > 40 and d['versions']['event']['schema'] == 3 and d['capabilities']['execution'] is False and d['capabilities']['decisions'] in (True, False)"
check /api/v1/health "d['status'] in ('ok', 'degraded') and 'freshness' in d"
check "/api/v1/events?schema=3&limit=5" "'events' in d and 'next' in d"
check "/api/v1/history?limit=5" "'events' in d and 'complete' in d and 'capped' in d"
check /api/v1/series "'buckets' in d and 'complete' in d"
check "/api/v1/spans?limit=5" "'items' in d and 'truncated' in d"
check /api/v1/concurrency "'buckets' in d and all('applies_to' in l for l in d['limits'])"
check "/api/v1/marks?limit=5" "'items' in d and 'kinds' in d"
check /api/v1/snapshot "'cursor' in d and 'state' in d"
check /api/v1/factory/status "d['factory_present'] is True"
check /api/v1/analytics/metrics "len(d['metrics']) > 40"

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
