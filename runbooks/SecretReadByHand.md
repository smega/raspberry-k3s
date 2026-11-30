# SecretReadByHand

**Severity:** warning (phone, normal priority)

A person read a Secret through the API: `kubectl get secret`, a list, a
watch, as `system:admin`, in the last 5 minutes
( `observability/loki-rules.yaml`, from the API audit log ).

The audit log records who, when, which Secret and from where, never the
value ( Metadata level, infra repo `projects/raspberry-k3s/k3s-config/` ).
Even printing only the keys reads the whole Secret: the values passed
through someone's terminal.

## Check

```
{namespace="kube-system", app="audit-log-tail"} | json | objectRef_resource="secrets"
```

in Grafana's Explore ( Loki ): `user_username`, `sourceIPs`, `userAgent`,
`objectRef_namespace`, `objectRef_name`. The laptop's kubectl shows as
`kubectl/... (darwin/arm64)`; k3s's own kubeconfig on the master as
`kubectl/... (linux/arm64)`.

## Fix

If it was you: nothing; the alert is the record. If it wasn't: the admin
certificate is out ( it is in every copy of the kubeconfig ). Rotate the
k3s client certificates ( `k3s certificate rotate` on the master ), then
the Secrets that were read ( `raspberry-k3s-private`
`credentials/inventory.yaml` says how, per Secret ).
