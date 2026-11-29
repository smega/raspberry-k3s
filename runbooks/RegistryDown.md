# RegistryDown, RegistryProbeMissing

**Severity:** critical ( phone, high priority ); RegistryProbeMissing
warning

The image registry, `registry.smdoes.eu` ( zot on centos, behind its
nginx ), hasn't answered `/v2/` for 4 minutes
( `monitoring/registry-probe.yaml` ).

What breaks: not the running pods, but every **new** pod of our images.
policy-controller reads each image's signature and attestations from the
registry before a pod is admitted, and with the registry gone it refuses
it, even when the image is already on the node. So a pod rescheduled off a
dead node, a rollout, a canary, a CronJob run of ours: none of them start
( dependency game day 2026-11-29 ). Third-party images aren't affected.

RegistryProbeMissing: no probe results at all, so RegistryDown can't fire.

## Check

```
curl -s -o /dev/null -w '%{http_code}\n' https://registry.smdoes.eu/v2/   # 401 is healthy
ssh -i ~/Downloads/ssh_keys/enyim root@centos 'docker ps -a --filter name=zot; docker logs --tail 20 zot'
kubectl get events -A --field-selector reason=FailedCreate | grep -i 'policy.sigstore.dev'
```

## Fix

Bring zot back first: `docker start zot` on centos, or whatever its log
says ( disk, certificate, the host ).

If something must start before that ( a node is down and its pods can't
move, a fix has to roll out ), the break-glass:

```
tools/registry-break-glass.sh on      # Flux stops applying image-policies/, the policies go to warn
# ... pods start, with a warning instead of a refusal
tools/registry-break-glass.sh off     # as soon as the registry is back: Flux puts enforce back
```

While it's on, an unsigned image would start too. Pods admitted meanwhile
keep running after `off`; their images are ours and were signed when they
were built, so nothing needs redoing. Images still have to be on the node
or pullable: a node that never had an image can't pull it with zot down,
break-glass or not.
