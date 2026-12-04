# PolicyWebhookFailingOpen

**Severity:** warning (phone, normal priority)

The API server sent an object to policy-controller's webhook
( `policy.sigstore.dev` ) and got no answer within 30 seconds ( 10 until
2026-12-04, `cosign.webhookTimeoutSeconds` in `policy-controller/values.yaml` ). The webhook
is `failurePolicy: Ignore`, so the object was admitted **without the
signature and attestation check** ( `monitoring/policy-webhook-rules.yaml` ).

Usually it is slowness, not an attack: on 2026-11-29 it happened 591
times in 24 hours, mostly at night, while the webhook pods were
CPU-throttled at a 300m limit ( raised to 1 CPU ). On 2026-12-02 63 objects
in an hour: TLS to Cloudflare from home was slow ( the `registry` probe's
`tls` and `processing` phases, `probe_http_duration_seconds` ), and each
check makes several registry calls in a row. The webhook logged a
refusal for some of them afterwards ( "wanted 2 policies, only validated
1", the check cut short ), which the API server never saw.

## Check

```
kubectl -n cosign-system get pods -o wide
kubectl -n cosign-system top pods
ssh root@kube-master 'journalctl -u k3s --since -1h | grep -c "failing open policy.sigstore.dev"'
kubectl -n cosign-system logs deploy/policy-controller-webhook --since=1h | grep '"admissionreview/allowed":false' | tail
```

Throttling over time: `container_cpu_cfs_throttled_periods_total` for
`cosign-system`. Slow Sigstore or registry ( `RegistryDown` ) slows the
checks too.

## Fix

- Throttled: more CPU for the webhook ( `policy-controller/values.yaml` ).
- Node busy ( Trivy scans at night ): move or spread the webhook pods.
- Did something unsigned start? Every running image of ours should pass:
  `tools/guardrails-audit.sh` style dry runs of each pod, or look at what
  started in that hour ( `kubectl get pods -A --sort-by=.metadata.creationTimestamp` ).
