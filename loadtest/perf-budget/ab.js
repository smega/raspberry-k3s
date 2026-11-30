// One measurement of the performance budget ( run-ab.sh ): a fixed
// arrival rate against one status-api endpoint, the latencies to a JSON
// summary. RATE requests a second for DURATION, at URL.
import http from 'k6/http';
import { check } from 'k6';

export const options = {
  scenarios: {
    fixed: {
      executor: 'constant-arrival-rate',
      rate: Number(__ENV.RATE || 200),
      timeUnit: '1s',
      duration: __ENV.DURATION || '20s',
      preAllocatedVUs: 20,
      maxVUs: 100,
    },
  },
  summaryTrendStats: ['med', 'p(95)', 'p(99)', 'max'],
};

export default function () {
  const r = http.get(__ENV.URL, { headers: { 'Accept-Encoding': 'gzip' } });
  check(r, { '200': (x) => x.status === 200 });
}

export function handleSummary(data) {
  const d = data.metrics.http_req_duration.values;
  return {
    [__ENV.OUT]: JSON.stringify({
      p50: d.med, p95: d['p(95)'], p99: d['p(99)'], max: d.max,
      requests: data.metrics.http_reqs.values.count,
      failed: data.metrics.http_req_failed.values.rate,
    }),
  };
}
