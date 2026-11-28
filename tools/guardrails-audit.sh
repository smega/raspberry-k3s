#!/bin/bash
# Which running pods would the guardrails ( guardrails/policies.yaml )
# refuse? Every pod outside kube-system is sent again as a server-side dry
# run under a new name, so the API server's own CEL decides, and its
# warnings are collected. Nothing is created.
#   tools/guardrails-audit.sh            one line per pod and broken rule
#   tools/guardrails-audit.sh --summary  per namespace and rule
set -uo pipefail
out=$(mktemp)
trap 'rm -f "$out"' EXIT
kubectl get pods -A --field-selector=status.phase=Running -o json | python3 -c '
import json, sys
for p in json.load(sys.stdin)["items"]:
    m = p["metadata"]
    if m["namespace"] == "kube-system":
        continue
    owner = (m.get("ownerReferences") or [{}])[0]
    spec = p["spec"]
    spec.pop("nodeName", None)
    clean = {"apiVersion": "v1", "kind": "Pod", "spec": spec, "metadata": {
        "generateName": "guardrails-audit-", "namespace": m["namespace"],
        "labels": {}, "ownerReferences": m.get("ownerReferences", [])}}
    # The owner reference only marks it long-running for the probe rule:
    # a dry run never reaches the owner.
    print(json.dumps({"ns": m["namespace"], "name": m["name"], "owner": owner.get("kind", "-"), "pod": clean}))
' | while read -r line; do
  ns=$(jq -r .ns <<<"$line"); name=$(jq -r .name <<<"$line")
  jq .pod <<<"$line" | kubectl create --dry-run=server -f - 2>&1 >/dev/null \
    | grep -o "ValidatingAdmissionPolicy 'guardrail-[a-z-]*'[^:]*: .*" \
    | sed -E "s/ValidatingAdmissionPolicy 'guardrail-([a-z-]*)'[^:]*: /\1\t/" \
    | while IFS=$'\t' read -r rule msg; do printf '%s\t%s\t%s\t%s\n' "$ns" "$name" "$rule" "$msg"; done
done > "$out"
if [ "${1:-}" = --summary ]; then
  total=$(kubectl get pods -A --field-selector=status.phase=Running --no-headers | awk '$1 != "kube-system"' | wc -l | tr -d ' ')
  echo "pods checked: $total, pods breaking a rule: $(cut -f1,2 "$out" | sort -u | wc -l | tr -d ' ')"
  cut -f1,3 "$out" | sort | uniq -c | sort -k2,2 -k1,1nr | awk '{printf "%-18s %-10s %s\n", $2, $3, $1}'
else
  column -t -s $'\t' "$out"
fi
