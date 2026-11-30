#!/usr/bin/env python3
"""A Prometheus stand-in for the performance budget ( perf-budget.yml ).

Serves recorded answers, so status-api runs in CI without the cluster:
  prom-stub.py serve  FIXTURE PORT
  prom-stub.py record FIXTURE PORT UPSTREAM   proxy to a real Prometheus,
                                              keep each answer

An answer is found by the path and the PromQL ( time, start, end and step
are ignored, they change every call ). Anything not recorded gets an
empty result: a new query in the code doesn't break the run, it just
measures less. The recording in prometheus.json.gz ( 2026-11-30 ) has the
node addresses and machine ids replaced; to record again, record into a
.json, then gzip it the same way.
"""
import gzip
import json
import sys
import urllib.parse
import urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

mode, fixture, port = sys.argv[1], sys.argv[2], int(sys.argv[3])
upstream = sys.argv[4].rstrip("/") if mode == "record" else None
try:
    with (gzip.open if fixture.endswith(".gz") else open)(fixture, "rt") as f:
        answers = json.load(f)
except FileNotFoundError:
    answers = {}

EMPTY = {"status": "success", "data": {"resultType": "vector", "result": []}}


def key(path, params):
    q = params.get("query", [""])[0]
    return path + " " + q


class H(BaseHTTPRequestHandler):
    def handle_one(self, params):
        path = urllib.parse.urlsplit(self.path).path
        k = key(path, params)
        if mode == "record":
            url = upstream + path + "?" + urllib.parse.urlencode(params, doseq=True)
            with urllib.request.urlopen(url, timeout=20) as r:
                body = r.read()
            answers[k] = json.loads(body)
            with open(fixture, "w") as f:
                json.dump(answers, f, indent=0, sort_keys=True)
        else:
            empty = dict(EMPTY)
            if path.endswith("query_range"):
                empty = {"status": "success", "data": {"resultType": "matrix", "result": []}}
            body = json.dumps(answers.get(k, empty)).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        self.handle_one(urllib.parse.parse_qs(urllib.parse.urlsplit(self.path).query))

    def do_POST(self):
        n = int(self.headers.get("Content-Length", 0))
        params = urllib.parse.parse_qs(self.rfile.read(n).decode())
        params.update(urllib.parse.parse_qs(urllib.parse.urlsplit(self.path).query))
        self.handle_one(params)

    def log_message(self, *a):
        pass


ThreadingHTTPServer(("127.0.0.1", port), H).serve_forever()
