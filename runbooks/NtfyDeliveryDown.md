# NtfyDeliveryDown

**Severity:** mail ( not the phone: this is the case where the phone hears
nothing )

Every alert path of the cluster ends at ntfy: Alertmanager, the
diagnostics, Flux's failures, and RunGuard on manage. When ntfy is down,
or the cluster can't reach it, nobody is told ( dependency game day
2026-11-29: FailedToSendAlerts fired after 11 min and went to ntfy too ).

So Alertmanager also sends its always-firing Watchdog to a check topic
every 20 minutes ( receiver `ntfy-check`,
`monitoring/kube-prometheus-stack-values.yaml` ), and manage reads it
back every 5 minutes ( `ntfy-delivery-check`, puppet-production
`sm_manage` ). Nothing for 45 minutes, or ntfy not answering: this mail,
through manage's postfix and Mailgun. A second one when it's back.

Not covered: manage itself down ( then RunGuard is down too ), and the
alert topic alone broken while the check topic works.

## Check

Which part is broken: ntfy, the way out of the cluster, or Alertmanager.

```
curl -sI https://ntfy.sh/ | head -1                      # ntfy itself
kubectl -n monitoring logs alertmanager-grafana-kube-prometheus-st-alertmanager-0 -c alertmanager --since=1h | grep -c 'Notify failed'
kubectl -n monitoring exec alertmanager-grafana-kube-prometheus-st-alertmanager-0 -c alertmanager -- wget -q -T 8 -O /dev/null https://ntfy.sh/ && echo reachable
ssh root@46.62.252.139 'journalctl -u ntfy-delivery-check --since -1h | tail'
```

Mask URLs before pasting logs anywhere: the topic is the channel's only
access control.

## Fix

- ntfy.sh down: nothing to fix here; look at Alertmanager's alerts by hand
  ( `kubectl -n monitoring port-forward svc/grafana-kube-prometheus-st-alertmanager 9093` )
  until it's back. Notifications held meanwhile go out at its next retry.
- The cluster can't reach it: DNS, the home line, an egress rule.
- Alertmanager or Prometheus down: Watchdog stops, RunGuard's
  "alertmanager watchdog" job pages too ( through ntfy, which works then ).
