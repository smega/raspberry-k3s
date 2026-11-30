#!/bin/bash
# The performance budget's A/B run ( .github/workflows/perf-budget.yml ):
# two status-api binaries, main's and the pull request's, on the same
# machine, against the same data, measured in turns ( main, PR, then PR,
# main, ... ) so a slow minute of the runner hits both. Each endpoint's
# p95 is the median of the rounds.
#   run-ab.sh MAIN_BIN PR_BIN STATUS_JSON OUT_DIR
# Env: RATE ( 200/s ), DURATION ( 20s ), ROUNDS ( 3 ), PATHS, K6_HOST
# ( 127.0.0.1; host.docker.internal on a Mac ).
# Prints a Markdown table; exits 1 when the PR is over budget: p95 25% and
# 2 ms worse than main, or any failed request.
set -euo pipefail
MAIN=$1 PR=$2 DATA=$3 OUT=$4
RATE=${RATE:-200} DURATION=${DURATION:-20s} ROUNDS=${ROUNDS:-3}
PATHS=${PATHS:-/api/status /api/nodes /api/traffic}
K6_HOST=${K6_HOST:-127.0.0.1}
HERE=$(cd "$(dirname "$0")" && pwd)
mkdir -p "$OUT"

python3 "$HERE/prom-stub.py" serve "$HERE/prometheus.json.gz" 19099 &
STUB=$!
sleep 1
kill -0 "$STUB" 2>/dev/null || { echo "the Prometheus stub didn't start ( port 19099 taken? )"; exit 2; }
API=""
cleanup() { [ -z "$API" ] || kill "$API" 2>/dev/null || true; kill "$STUB" 2>/dev/null || true; }
trap cleanup EXIT

start() {
  STATUS_DATA_FILE=$DATA PROMETHEUS_URL=http://127.0.0.1:19099 GIN_MODE=release "$1" > "$OUT/api-$2.log" 2>&1 &
  API=$!
  for _ in $(seq 1 50); do curl -sf -o /dev/null http://127.0.0.1:8080/healthz && return; sleep 0.2; done
  echo "status-api ($2) didn't start:"; tail -5 "$OUT/api-$2.log"; exit 2
}
stop() { kill "$API"; wait "$API" 2>/dev/null || true; API=""; }
k6() {
  # As this user: k6's image runs as its own, which can't write to $OUT.
  docker run --rm --network host --user "$(id -u):$(id -g)" -v "$HERE:/s:ro" -v "$OUT:/out" \
    -e URL="http://$K6_HOST:8080$1" -e RATE="$RATE" -e DURATION="$2" -e OUT="/out/$3" \
    docker.io/grafana/k6:1.8.3 run --quiet /s/ab.js > /dev/null
}

for r in $(seq 1 "$ROUNDS"); do
  order="main pr"; [ $((r % 2)) = 0 ] && order="pr main"
  for who in $order; do
    bin=$MAIN; [ "$who" = pr ] && bin=$PR
    start "$bin" "$who"
    for p in $PATHS; do
      name=$(echo "$p" | tr '/' '_')
      k6 "$p" 5s "warm$name.json"   # caches and connections, not counted
      k6 "$p" "$DURATION" "$who$name.r$r.json"
    done
    stop
  done
done

# Exit 1 = over budget; a crash here is 2, like a failed start.
python3 - "$OUT" "$ROUNDS" $PATHS <<'PY' || exit $?
import json, statistics, sys
sys.excepthook = lambda t, e, tb: (print(f"measurement incomplete: {t.__name__}: {e}", file=sys.stderr), sys.exit(2))
out, rounds, paths = sys.argv[1], int(sys.argv[2]), sys.argv[3:]
over = False
print("| endpoint | main p95 | PR p95 | change | PR failed | budget |")
print("|---|---|---|---|---|---|")
for p in paths:
    n = p.replace("/", "_")
    res = {w: [json.load(open(f"{out}/{w}{n}.r{r}.json")) for r in range(1, rounds + 1)] for w in ("main", "pr")}
    m = statistics.median(x["p95"] for x in res["main"])
    q = statistics.median(x["p95"] for x in res["pr"])
    failed = max(x["failed"] for x in res["pr"])
    bad = (q > m * 1.25 and q - m > 2) or failed > 0
    over |= bad
    print(f"| `{p}` | {m:.1f} ms | {q:.1f} ms | {(q - m) / m * 100:+.0f}% | {failed * 100:.2f}% | {'**over**' if bad else 'ok'} |")
sys.exit(1 if over else 0)
PY
