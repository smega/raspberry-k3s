"""What the cluster thinks of this node, for the second LED.

Polled from the Kubernetes API ( the node, Flagger canaries and their pods )
and Alertmanager ( active alerts, silenced and inhibited ones left out ),
read-only. decide() is the whole policy, kept free of I/O so it can be
tested without a cluster.

States, first match wins:
  critical     NotReady, or a critical alert about this node
  warning      a warning alert about this node
  experiment   a game day ( node annotation smega.eu/game-day, set by the
               infra game-day scripts ) or a canary pod on this node
  maintenance  cordoned ( kured, node-remediator, by hand )
  ok           none of the above
  unknown      no answer from the API for STALE_SECONDS

A game day comes before maintenance on purpose: drain-test cordons the
node, and "game day" says more than "cordoned" while it runs.
"""

import json
import os
import ssl
import threading
import time
import urllib.parse
import urllib.request

SA_DIR = "/var/run/secrets/kubernetes.io/serviceaccount"
API = "https://kubernetes.default.svc"
ALERTMANAGER_URL = os.environ.get(
    "ALERTMANAGER_URL", "http://grafana-kube-prometheus-st-alertmanager.monitoring.svc:9093")
POLL_SECONDS = float(os.environ.get("NODE_STATE_POLL_SECONDS", "15"))
STALE_SECONDS = float(os.environ.get("NODE_STATE_STALE_SECONDS", "90"))

GAME_DAY_ANNOTATION = "smega.eu/game-day"
CORDONED_BY_ANNOTATION = "smega.eu/cordoned-by"

# Flagger phases in which canary pods take traffic.
ACTIVE_CANARY_PHASES = {"Progressing", "WaitingPromotion", "Promoting", "Finalising"}

# info, notice and none ( Watchdog, InfoInhibitor, NodeMaintenance ) don't
# light anything: cordons have their own colour.
SEVERITY_STATE = {"critical": "critical", "warning": "warning"}


def node_ips(node):
    return {a["address"] for a in node.get("status", {}).get("addresses", [])
            if a.get("type") == "InternalIP"}


def alert_is_about(alert, name, ips):
    """An alert is about this node when its node label names it, or its
    instance is the node's own address ( node-exporter :9100, kubelet
    :10250 ). Pod addresses ( kube-state-metrics ) say nothing about where
    the problem is."""
    labels = alert.get("labels", {})
    if labels.get("node") == name:
        return True
    host = labels.get("instance", "").rsplit(":", 1)[0]
    return host in ips


def decide(node, alerts, canaries_here):
    """Returns ( state, reason ) for one node.

    node: the Node object; alerts: Alertmanager v2 alerts, already only
    the active ones; canaries_here: names of canaries with a pod on it."""
    name = node["metadata"]["name"]
    annotations = node["metadata"].get("annotations") or {}
    ready = next((c.get("status") for c in node.get("status", {}).get("conditions", [])
                  if c.get("type") == "Ready"), None)
    if ready != "True":
        return "critical", "NotReady"

    ips = node_ips(node)
    worst = None
    for alert in alerts:
        state = SEVERITY_STATE.get(alert.get("labels", {}).get("severity"))
        if not state or not alert_is_about(alert, name, ips):
            continue
        if worst is None or (state == "critical" and worst[0] != "critical"):
            worst = (state, alert["labels"].get("alertname", "?"))
    if worst:
        return worst

    if annotations.get(GAME_DAY_ANNOTATION):
        return "experiment", "game day: " + annotations[GAME_DAY_ANNOTATION]
    if canaries_here:
        return "experiment", "canary: " + ", ".join(sorted(canaries_here))
    if node.get("spec", {}).get("unschedulable"):
        return "maintenance", "cordoned by " + annotations.get(CORDONED_BY_ANNOTATION, "someone")
    return "ok", "fine"


class Cluster:
    """Thin read-only client: the pod's service account and Alertmanager."""

    def __init__(self):
        self.ctx = ssl.create_default_context(cafile=os.path.join(SA_DIR, "ca.crt"))

    def api(self, path, **query):
        with open(os.path.join(SA_DIR, "token")) as f:  # re-read: projected tokens rotate
            token = f.read().strip()
        url = API + path + ("?" + urllib.parse.urlencode(query) if query else "")
        req = urllib.request.Request(url, headers={"Authorization": "Bearer " + token})
        with urllib.request.urlopen(req, timeout=10, context=self.ctx) as r:
            return json.load(r)

    def alerts(self):
        url = ALERTMANAGER_URL + "/api/v2/alerts?active=true&silenced=false&inhibited=false"
        with urllib.request.urlopen(url, timeout=10) as r:
            return json.load(r)

    def canaries_on(self, node_name):
        found = set()
        for c in self.api("/apis/flagger.app/v1beta1/canaries")["items"]:
            if c.get("status", {}).get("phase") not in ACTIVE_CANARY_PHASES:
                continue
            ns, target = c["metadata"]["namespace"], c["spec"]["targetRef"]["name"]
            selector = self.api(f"/apis/apps/v1/namespaces/{ns}/deployments/{target}")["spec"]["selector"]
            labels = ",".join(f"{k}={v}" for k, v in selector.get("matchLabels", {}).items())
            pods = self.api(f"/api/v1/namespaces/{ns}/pods", labelSelector=labels,
                            fieldSelector="spec.nodeName=" + node_name)["items"]
            if pods:
                found.add(c["metadata"]["name"])
        return found


class NodeStateWatcher(threading.Thread):
    """Polls in the background; current() never blocks the LED loop."""

    def __init__(self, node_name, log):
        super().__init__(daemon=True)
        self.node_name = node_name
        self.log = log
        self.state = ("unknown", "starting")
        self.updated = 0.0
        self.last_error = None

    def current(self):
        if time.monotonic() - self.updated > STALE_SECONDS:
            return "unknown", self.last_error or "no answer yet"
        return self.state

    def run(self):
        cluster = Cluster()
        while True:
            try:
                node = cluster.api("/api/v1/nodes/" + self.node_name)
                state = decide(node, cluster.alerts(), cluster.canaries_on(self.node_name))
                if state != self.state:
                    self.log(f"node state: {state[0]} ( {state[1]} )")
                self.state, self.updated, self.last_error = state, time.monotonic(), None
            except Exception as e:  # noqa: BLE001 - any failure: keep the last state until stale
                error = f"{type(e).__name__}: {e}"
                if error != self.last_error:
                    self.log("node state poll failed: " + error)
                self.last_error = error
            time.sleep(POLL_SECONDS)
