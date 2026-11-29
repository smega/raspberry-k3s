#!/bin/bash
# Break-glass for an image registry outage ( runbooks/RegistryDown.md ).
# With zot down, policy-controller can't read signatures and refuses every
# new pod of our images. `on` lets them through for a while: Flux stops
# applying image-policies/, and the three ClusterImagePolicies go to warn
# mode, so a pod that fails the check is admitted with a warning instead.
# `off` hands the policies back to Flux, which puts enforce back.
#   tools/registry-break-glass.sh on|off|status
#
# On is weaker security: an unsigned image would start too. Use it only
# while the registry is down and something needs to start, and turn it off
# as soon as RegistryDown resolves.
set -euo pipefail
POLICIES=(raspberry-images raspberry-attestations raspberry-preview)

status() {
  printf 'Flux image-policies suspended: %s\n' \
    "$(kubectl -n flux-system get kustomization image-policies -o jsonpath='{.spec.suspend}')"
  kubectl get clusterimagepolicy "${POLICIES[@]}" -o custom-columns=POLICY:.metadata.name,MODE:.spec.mode
}

case ${1:-} in
on)
  kubectl -n flux-system patch kustomization image-policies --type=merge -p '{"spec":{"suspend":true}}' >/dev/null
  for p in "${POLICIES[@]}"; do
    kubectl patch clusterimagepolicy "$p" --type=merge -p '{"spec":{"mode":"warn"}}' >/dev/null
  done
  status
  echo "ON: unsigned images are admitted too. Turn it off once the registry is back."
  ;;
off)
  kubectl -n flux-system patch kustomization image-policies --type=merge -p '{"spec":{"suspend":false}}' >/dev/null
  kubectl -n flux-system annotate kustomization image-policies reconcile.fluxcd.io/requestedAt="$(date +%s)" --overwrite >/dev/null
  for _ in $(seq 1 30); do
    modes=$(kubectl get clusterimagepolicy "${POLICIES[@]}" -o jsonpath='{.items[*].spec.mode}')
    [ "$modes" = "enforce enforce enforce" ] && break
    sleep 5
  done
  status
  [ "$modes" = "enforce enforce enforce" ] || { echo "Flux hasn't put enforce back yet: check 'flux get kustomizations image-policies'"; exit 1; }
  ;;
status) status ;;
*) echo "usage: $0 on|off|status"; exit 2 ;;
esac
