# CapacityRunningOut

**Severity:** warning (phone, normal priority)

At the rate of the last week, a node's root disk reaches 90%, or its free
memory drops under 10%, within three weeks ( `monitoring/capacity-rules.yaml`,
`node:disk_days_until_90pct`, `node:memory_days_until_10pct` ). The
status page's Cluster tab shows the same forecast under each node.

Not urgent the day it fires: it is there so the fix can wait for a calm
evening.

## Check

```
kubectl get nodes
ssh root@<node> 'df -h /; du -xsh /var/lib/rancher/k3s/agent/containerd /var/log /var/lib/rancher/k3s/storage 2>/dev/null'
ssh root@<node> 'k3s crictl images | wc -l'
```

The kubelet deletes unused images from 85% disk use. A disk heading for
90% means something else grows ( logs, a local-path volume ) or images are
all in use. Memory: `kubectl top pods -A --sort-by=memory` and the node's
`node_memory_MemAvailable_bytes` over the week.

Memory only forecasts when both the last 7 days and the last 3 days fall,
and the later date counts. A step ( a drain moving pods over, a reboot and
the k3s server growing back ) falls over the week but not over 3 days, so
it no longer fires on its own; it leaves the 7-day window a week later.

## Fix

Prune what grows ( `k3s crictl rmi --prune`, journald's size, a volume's
retention ), or move a workload off the node.
