# UpdateWaitingTooLong, VersionDriftCheckFailing

**Severity:** warning (phone, normal priority)

alert-diagnostics checks every 6 hours how out of date the cluster is
( `alert-diagnostics/drift.go` ): each open Renovate pull request is an
update not running yet, and k3s is compared with its stable channel. The
status page's Cluster tab shows the list.

- **UpdateWaitingTooLong:** one of them has waited over 30 days. Renovate
  merges minor and patch updates by itself, so what waits is usually a
  major version ( a breaking change to read ) or a k3s release.
- **VersionDriftCheckFailing:** the check couldn't read GitHub, the k3s
  channels or the nodes for a day.

## Check

```
gh pr list -R smega/raspberry-k3s --author app/renovate
curl -s https://update.k3s.io/v1-release/channels | jq -r '.data[] | select(.name=="stable") | .latest'
kubectl get nodes -o wide
kubectl -n monitoring logs deploy/alert-diagnostics | grep drift
```

## Fix

Read the pull request's release notes, merge it ( the checks, the canary
and the rollback cover the rest ), or close it with a comment saying why
not now; Renovate won't open it again until the next major. k3s: the
upgrade plan in `system-upgrade/`.

A failing check: usually GitHub's limit for unauthenticated calls ( 60 an
hour per address, the check makes 3-4 every 6 hours ) or the egress.
