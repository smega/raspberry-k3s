# Guardrails

Four ValidatingAdmissionPolicies ( `policies.yaml` ): CEL rules the API
server checks itself on every new pod. No controller, no webhook, nothing
that can be down or take memory.

| Rule | A pod breaks it when |
|---|---|
| resources | a container has no memory request, memory limit or CPU request |
| probes | a container of a ReplicaSet, StatefulSet or DaemonSet pod has no readiness probe |
| image-tag | an image has no tag, or `latest`, and no digest |
| non-root | neither the pod nor every container sets `runAsNonRoot` |

Namespaces labelled `smega.eu/guardrails=enforce` get Deny. All others
except kube-system get Warn and Audit: a violation shows as a warning in
`kubectl` and Flux, and in `apiserver_validating_admission_policy_check_total`.

## Audit first

`tools/guardrails-audit.sh` sends every running pod again as a server-side
dry run, so the API server's own CEL decides. 2026-11-28, 53 pods outside
kube-system:

| Namespace | resources | probes | image-tag | non-root |
|---|---|---|---|---|
| public-demo |  | 4 |  |  |
| public-dashboard |  | 4 |  |  |
| cpu-led |  | 4 |  | 4 |
| monitoring | 3 | 8 |  | 4 |
| observability | 1 | 1 |  |  |
| flagger-system |  |  |  | 2 |
| cosign-system |  |  |  | 2 |
| system-upgrade | 1 | 1 |  |  |
| trivy-system |  |  |  | 1 |

The finding that mattered: my own public pods ( status-api, status-web,
the dashboard's backend and web ) had no readiness probe at all. A new
pod got traffic the moment its container started. Fixed, and those two
namespaces enforce now.

Nobody uses `latest` anywhere. The rest are mostly charts' sidecars
( config-reloader, Grafana's sidecars ) and two of my own that need root
or have nothing to probe: pi-temp-led drives two GPIO LEDs, sd-card-health
writes to the node's card. They stay in audit; a chart's sidecar is the
chart's to fix.
