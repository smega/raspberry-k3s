# NodeClockOff

**Severity:** warning (phone, normal priority)

A node's clock differs from Prometheus's by more than 5 seconds for 5
minutes ( `monitoring/node-clock-rules.yaml` ). The nodes sync with
systemd-timesyncd; normal is well under a second.

What it breaks: logs and traces from the node land at the wrong time
( Loki may refuse lines too far in the future ), TLS certificates and
tokens can look not yet valid or expired once the skew passes their
margins, and metrics the node timestamps itself look shifted.

NodeClockSkewDetected doesn't catch this: it reads the kernel's NTP
offset, which stays near 0 when the sync daemon is stopped ( dependency
game day 2026-11-29: 10 minutes ahead, only NodeClockNotSynchronising
fired, after 10 minutes ).

## Check

```
ssh root@<node> 'date -u; timedatectl; systemctl status systemd-timesyncd --no-pager | tail -5'
date -u                                    # here, to compare
```

## Fix

```
ssh root@<node> 'systemctl restart systemd-timesyncd; sleep 5; timedatectl show -p NTPSynchronized'
```

timesyncd steps a large offset at once. If it can't reach a server: the
router's DNS or the internet ( `timedatectl timesync-status` shows which
server it tried ). A Pi has no battery-backed clock: after a boot without
network it starts from the last saved time.
