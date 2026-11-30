# Performance budget

Run by `.github/workflows/perf-budget.yml` on every pull request that
changes `backend/` or `frontend/`; the result is a comment on the PR.

- `run-ab.sh`: status-api from main and from the PR, on the same machine,
  measured in turns with k6 ( `ab.js` ). Red: p95 25% and 2 ms worse, or
  failed requests.
- `bundle-size.sh`: the front end's gzipped size, main against the PR.
  Red: over 10% and over 2 KB more.
- `prom-stub.py`, `prometheus.json.gz`: recorded Prometheus answers, so
  status-api runs without the cluster. Node addresses and machine ids in
  the recording are replaced.

By hand, on a Mac ( k6 runs in Docker, which reaches the host by name ):

```
(cd backend && go build -o /tmp/main-api .)   # and the other one
curl -s -H 'Accept-Encoding: identity' https://api-status.smega.eu/api/status -o /tmp/status.json
K6_HOST=host.docker.internal loadtest/perf-budget/run-ab.sh /tmp/main-api /tmp/pr-api /tmp/status.json /tmp/ab
```

Checked on 2026-11-30: the same binary against itself stays within
0.3 ms; a PR binary with 5 ms added to `/api/status` is caught ( +246% ).
