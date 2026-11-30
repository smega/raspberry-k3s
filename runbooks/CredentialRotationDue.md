# CredentialRotationDue, CredentialRotationMissing

**Severity:** warning (phone, normal priority)

Every credential the cluster and its tooling depend on is in the private
repo's inventory ( `credentials/inventory.yaml` ), with how often it
should change ( `rotate_every`: 30, 180 or 365 days, or never ) and when
it last did ( `changed` ). `credentials/render.py` turns that into rules.

- **CredentialRotationDue:** one is older than its `rotate_every`. A
  credential nobody knows the age of counts as due: find out when it was
  made, or rotate it.
- **CredentialRotationMissing:** one that rotates itself ( `rotation: auto`,
  today phone-actions' signing key ) has no change time at all for 2 hours:
  the rotation never ran, its record ConfigMap lost the time, or
  alert-diagnostics can't read it.

## Check

```
python3 credentials/render.py            # in raspberry-k3s-private: lists what's due
kubectl -n phone-actions get cronjob,jobs
kubectl -n phone-actions get configmap phone-actions-key-rotation -o jsonpath='{.data}'
kubectl -n monitoring logs deploy/alert-diagnostics | grep credential
```

## Fix

Due: follow the entry's `rotate` line, then set `changed` to today, run
`python3 credentials/render.py`, commit. The secrets live as SOPS files in
the same repo: change them there, never with kubectl ( Flux puts the old
value back ).

The self-rotating key: `kubectl -n phone-actions create job
--from=cronjob/rotate-key rotate-now`, then look at the job's log.
Buttons sent before it stop working; nothing else does.
