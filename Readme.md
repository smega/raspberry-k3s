# Raspberry Pi k3s lab

A small, public-safe demo running on a home Raspberry Pi k3s cluster. Live at:

- [status.smega.eu](https://status.smega.eu) -- a public status page for the
  small services I run myself, checked every 5 minutes by a Kubernetes
  CronJob on this same cluster, plus live CPU temperature, CPU and memory
  usage of each Pi in the cluster.
- [cluster.smega.eu](https://cluster.smega.eu) -- a readonly dashboard showing
  selected live cluster state (pods, services, deployments, nodes, etc), also
  open source: [cluster-dashboard](https://github.com/smega/cluster-dashboard).

## Layout

- `frontend/` -- Preact status page served at status.smega.eu.
- `backend/` -- Go/Gin API serving `frontend/`'s data (api-status.smega.eu). A
  thin read-only layer: it just serves whatever JSON the checker last wrote.
  `/api/nodes` adds live per-node stats (CPU temperature, CPU, memory, load,
  uptime, Ready/reachable state, and 24h temperature/CPU/memory history)
  from the cluster's own Prometheus (kube-prometheus-stack + node-exporter
  + kube-state-metrics, `PROMETHEUS_URL`). The node list comes from
  kube-state-metrics, so a Pi that is down still shows up, marked
  unreachable. It only runs
  fixed queries, caches the answer for 15s, and labels nodes as
  "Pi #N - role" instead of exposing hostnames or IPs.
  `/api/release` reports the last canary release of the status page
  (promoted or rolled back, when, how long), read from Flagger's
  `flagger_canary_status` series.
  `/api/dora` reports the four DORA metrics for the status page over 30
  days (see "Delivery metrics" below), cached for 10 minutes.
  `/badge/<service>.svg` serves a shields-style uptime badge per service
  (slug of its name, e.g. `personal-site`), for READMEs.
  On a separate, unrouted port (9100) it also exposes the checker's results
  as Prometheus metrics (`status_service_up`, latency, data age, and
  `status_service_error` with the reason while a check fails), which feed
  the SLO burn-rate alerts in `deployments/11-status-slo-alerts.yaml`.
- `.github/workflows/` -- CI: every push to main builds the images whose
  directory changed (arm64, `main-<unix time>-<sha>` tags), signs them with
  cosign and scans them with Trivy (see "CI/CD" below).
- `cron/` -- a Python CronJob (`check_status.py`) that checks each configured
  service every 5 minutes, keeps a rolling 24h history per service, and
  patches the result into a ConfigMap.
- `pi-temp-led/` -- a DaemonSet that drives two RGB LEDs on every Pi: one
  from its own CPU load (blue when idle, red when busy), one from what the
  cluster thinks of the node (alerts, game days and canaries, cordons),
  plus its own manifests and README. The status page's two dots per node
  show the same colors, from the metrics the pods export.
- `clusters/home/` -- Flux: the cluster follows this repo (see "GitOps"
  below).
- `monitoring/` -- kube-prometheus-stack and the blackbox exporter as Flux
  HelmReleases, their values files, and Prometheus's storage (a local PV on
  a USB stick in the control-plane Pi).
- `kong/` -- Kong (the cluster's Gateway API implementation) as a Flux
  HelmRelease and its values: 2 gateway and 2 controller replicas on
  different Pis.
- `content/` -- text the status page loads at runtime (the incident log),
  served from a ConfigMap: a new entry is a commit, no image build.
- `slo/` -- the SLOs as short Sloth specs; `slo/generate.sh` turns them into
  the recording rules in `deployments/21-slos.generated.yaml` ( see "SLOs
  from real traffic" below ).
- `runbooks/` -- one page per alert defined here (what fired, impact,
  how to check, how to fix, history); each rule links its page in
  `runbook_url`.
- `postmortems/` -- blameless write-ups of what went wrong and what changed
  afterwards; the short versions are in the status page's incident log.
- `flagger/` -- Flagger (canary releases through the Gateway API) and its
  load tester, which runs the canary checks; see "Canary releases" below.
- `observability/` -- Loki, Tempo and Alloy: pod logs and traces from
  status-api and the checker, shown in Grafana (see "Logs and traces").
- `image-policies/` -- what the policy-controller requires of every own
  image at admission: the CI signature, an SBOM and SLSA provenance.
- `loadtest/` -- a k6 ramp test run as a Job, and its results.
- `node-health/` and `node-remediator/` -- a node that is Ready but sick
  ( a slow SD card ) is cordoned and drained by itself; see "Sick nodes
  drain themselves" below.
- `kured/` -- automatic, one-at-a-time node reboots after OS updates
  (Mon/Tue/Thu 03:00-06:00, never while an alert is firing).
- `system-upgrade/` -- system-upgrade-controller and the Plans that keep
  k3s on the latest 1.37.x (Wednesdays 02:30-06:00).
- `deployments/` -- the rest of the Kubernetes manifests (namespaces, RBAC,
  the apps above, the Gateway/HTTPRoutes, and the readonly dashboard),
  applied roughly in filename order.

## CI/CD

```
git push main
  -> GitHub Actions (images.yml -> build-image.yml, arm64 runner)
       build, Trivy gate (fixable CRITICAL stops it), push
         registry.smdoes.eu/raspberry/<image>:main-<time>-<sha>
       cosign sign (keyless, GitHub OIDC), Trivy -> Security tab
       cosign attest: SBOM (SPDX, syft) + SLSA v1 provenance
  -> Flux image automation (image-automation/)
       ImagePolicy picks the newest main-* tag
       ImageUpdateAutomation commits it into the manifest ("Deploy new images")
  -> Flux applies that commit like any other change
  -> policy-controller checks, when the pod is created (image-policies/):
       signed by build-image.yml on main, an SBOM, and provenance whose
       builder is that workflow; otherwise the pod is refused
  -> status-web only: Flagger releases it as a canary (below)
```

No `:latest` anywhere: a tag is never moved, so every pod runs exactly the
build git names, and a rollback is a `git revert` of the "Deploy new
images" commit. The manifests carry `# {"$imagepolicy": ...}` markers that
tell Flux which line to update. smega/cluster-dashboard uses the same
build workflow for its two images. Actions are pinned to commit SHAs;
Renovate (`renovate.json`) proposes updates to them, to base images and to
the Helm charts, never to the images Flux deploys.

The provenance is written by the build job itself (SLSA Build L2, not L3),
and both attestations use cosign's legacy format (an `.att` tag): the
policy-controller can't find the newer bundle format, which is also why
GitHub's own `attest-build-provenance` isn't used. A cached rebuild of an
unchanged image gives the same digest, so the attestations cover every
tag that points at it.

### Dependency updates that merge themselves

Renovate opens its pull requests on Monday mornings, after a release has
been out for 14 days. Every pull request that changes an image's source is
built and scanned exactly as main would be ( `.github/workflows/pr-checks.yml`:
the tests in the Dockerfile, the Trivy gate; nothing pushed or signed ).
For the status page's own dependencies ( `frontend/`, `backend/` ) and
GitHub Actions, minor, patch and digest updates merge themselves once that
passes, on weekdays between 9 and 4, when I'm around. The merge is not the
last gate: the new image still goes out as a canary that rolls back by
itself. Helm charts, k3s, Flux and the checker stay manual
( `renovate.json` ).

### What a pull request would change

Every pull request that touches what Flux applies gets one comment, kept
up to date on each push ( `.github/workflows/flux-diff.yml` ): every
Flux Kustomization and HelmRelease rendered on main and on the PR
( flux-local, charts included ), the difference, and how many objects it
removes. The PR's objects are validated against their schemas first
( kubeconform, CRDs included ), and a broken one fails the check.

It compares main with the PR, not with the running cluster: `flux diff`
needs the API server, and CI has no way in. The private repo's
Kustomizations are skipped.

### Canary releases

A new status-web or status-api image doesn't replace the running one
( status-api since 2026-11-21, `deployments/18-status-api-canary.yaml`,
with a smoke test of the endpoints the page needs ). Flagger
(`flagger/`, the Canary in `deployments/14-status-web-canary.yaml`) keeps
the live version as `status-web-primary` and starts the new build next to
it, then:

```
pre-rollout   smoke test against the canary alone, before any traffic
every 30s     smoke test again + no container restarts (Prometheus),
              then +10% of the traffic (HTTPRoute backend weights, Kong)
at 50%        promote: the primary gets the new version, canary to zero
3 failures    roll back: all traffic to the primary, CanaryRolledBack alert
```

About 4 minutes either way. The smoke test fetches the page, the JS bundle
it references and the incident log JSON from the canary Service. The gate
is synthetic on purpose: Kong builds one upstream from both weighted
backends, so its metrics can't say which version answered, and 10% of
this page's traffic is too few requests to judge. Flagger owns the
`status-web` Services and HTTPRoute; the replica count is an HPA (min 2)
so Flux doesn't fight Flagger's scaling; the incident log ConfigMap is
left out of Flagger's config tracking, so text still updates in place.

**Rollback test (2026-11-19):** a deliberately broken build (the page's
root element renamed: the build passes, the page renders empty) failed
the pre-rollout smoke test three times and was rolled back after about 2
minutes without getting a single request; a probe through Cloudflare
every second saw 609 good pages and no errors through the whole test.

### Error budget policy

When a service served from the cluster ( the Cluster dashboard )
has spent its 30-day error budget, new versions stop going out by
themselves ( `deployments/15-deploy-freeze.yaml` ):

```
decide    DeployFreeze alert: status_service_error_budget_remaining_ratio <= 0
          ( status-api exports the checker's budget, the number on the page )
enforce   deploy-freeze CronJob, every 5 min: suspends Flux's image
          automation while the alert fires, resumes it when it stops
```

The status page shows it under the last release on the Cluster tab: the
budget left while deploys run, and when and why they froze while frozen
( status-api's `/api/freeze`, read from the same alert ).

It only resumes a freeze it set itself ( annotation `smega.eu/frozen-by` ),
never a suspend made by hand, and if Prometheus can't be asked it changes
nothing. Only automatic tag updates stop: a hotfix goes out as a hand-made
commit of the image tag, applied by Flux like any other change. The
services on the VPS don't count; their failures say nothing about this
cluster's releases. Runbook: `runbooks/DeployFreeze.md`.

### SLOs from real traffic

The checker asks each site once every 5 minutes. Kong now also counts
every request visitors make, per route, with its status code and latency
( the prometheus plugin, `kong/metrics.yaml` ), and
`deployments/17-traffic-slo.yaml` turns that into a second set of SLOs:

```
availability  99.5% of requests not 5xx, every public route
latency       99% under 250 ms for the status page, under 2 s for its API
```

Same multi-window burn rates as the checker SLOs, with one addition for
low traffic: an alert also needs a minimum number of bad requests, so a
single 502 in a quiet hour doesn't page. The rules have promtool tests
( `tools/rule-tests/run.sh` ). The Cluster tab shows the last 24 hours
( `/api/traffic` ).

Both kinds of SLO, the checker's and the traffic's, are written as
[Sloth](https://github.com/slok/sloth) specs in `slo/`: an objective and
an SLI query each. Sloth generates the standard recording rules
( `slo:sli_error:ratio_rate<window>`, budget left, burn rate ) into
`deployments/21-slos.generated.yaml`, and the Grafana dashboard "SLOs" reads
them. The alerts stay hand-written on top of those series, because each
needs a guard Sloth's own alerts can't express: at least 2 failed checks,
or a minimum number of bad requests, since traffic here is a few requests
a minute. CI ( `.github/workflows/rules.yml` ) regenerates the file and runs
the alerts' unit tests ( `tools/rule-tests/` ).

### Power use

A Pi 4 can't measure its own power draw, so a metering smart plug
( SONOFF S60TPG-M, Matter over Wi-Fi ) sits in front of the USB hub that
feeds all four Pis. Home Assistant reads it over Matter, Prometheus scrapes
Home Assistant's `/api/prometheus` once a minute, and recording rules
( `monitoring/home-power-rules.yaml` ) turn it into watts, kWh and a
monthly estimate. The Cluster tab shows them with the cost at the home
tariff ( `/api/power` ), and charts for the last day's watts and current
and the 24-hour average over the last week. First reading: about 14 W for
the whole cluster; the current is about twice what the watts suggest
( power factor ~0.5, the USB power supplies draw it in pulses ).

Where the watts go: the plug sees one number, so a measured load prices
the work. Four cores busy for ten minutes ( one per Pi, 2026-11-28 ) took
the cluster from 14.4 W to 18.5 W: 1.09 W per busy core at the wall. Each
namespace's CPU time is priced at that, k3s and the OS get what no
container used, and the rest is the floor: four idle Pis, the hub, the
power supplies. The floor is about four fifths of the bill. From these the
Cluster tab shows a request's energy ( Kong and the public apps, over the
day's requests ) and the last release's: the extra CPU its canary analysis
used against the same length of time just before. The builds themselves
run on GitHub's machines.

### Alerts that arrive with their diagnostics

Every alert that goes to my phone is followed by a quiet second message
with what I would look at first, so the first minutes of an incident
start from facts, not from opening laptops:

```
events       the pod's, workload's or node's Kubernetes events
logs         its last lines from Loki ( or errors in its namespace )
last change  its last rollout, the git revision Flux runs, Flux not ready
SLO          the error budgets, and what else is firing
```

`alert-diagnostics/` is a small Go service ( standard library only,
read-only RBAC ) that Alertmanager posts to next to ntfy
( `monitoring/alert-diagnostics.yaml` ). Separate webhooks: if it is down,
the alert still arrives, only without the follow-up.

### Fixing it from the notification

The diagnostics message has buttons: restart the alert's Deployment,
cordon or uncordon its node, silence it for an hour. A tap goes to
`api-status.smega.eu/act/<token>` and `phone-actions/` does that one
thing.

```
token        HMAC-signed: one action, one target, 30 minutes, once
             ( the used ones in a ConfigMap, compare-and-swap )
allowed      restart in public-demo, public-dashboard, monitoring and
             observability; cordon and uncordon workers, never the
             control plane; silence one alert
checked      when alert-diagnostics asks for the button, and again on
             the tap; a GET only says what it would do
reachable    /act/ through Kong, rate limited; minting on an internal
             port only alert-diagnostics can reach
rights       its own namespace and ServiceAccount, Roles for exactly
             those verbs; alert-diagnostics stays read-only
told         an Event on the object and a "Done from the phone" message
```

Tested 2026-11-28: a used button answers 409, a forged or edited token
403, a control-plane cordon is refused, a kube-system restart isn't even
minted.

### How out of date is it?

Renovate opens a pull request for every newer chart, image, library and
CI action and merges minor and patch ones itself, so its open pull
requests are the list of what isn't running yet. alert-diagnostics reads
them every 6 hours, with k3s's stable channel against the nodes' version
( `alert-diagnostics/drift.go` ): `version_drift_days` per update, and the
median wait of the last 30 days' merged ones. An update waiting over 30
days alerts ( `UpdateWaitingTooLong` ), and the Cluster tab lists them.
First reading, 2026-11-29: three waiting ( two majors, 5 days; a chart
patch, 3 days ), merged ones waited a median of 1.3 days, k3s current.

### RPO and RTO, measured

The Cluster tab says what a failure right now would cost: the age of the
last good k3s backup ( every 6 hours to the VPS; the backup script on
kube-master leaves its time in a ConfigMap, alert-diagnostics turns it
into `k3s_backup_last_success_timestamp_seconds` ), how long the weekly
restore test took to bring the newest backup up ( 8 s ), and the 9.6
minutes a rebuild from git took on 2026-11-18. Everything else is in git;
metrics and logs aren't backed up, by choice.

### Capacity, forecast

Like the SD card wear forecast: at last week's rate, days until a node's
root disk is 90% full or its free memory under 10%
( `monitoring/capacity-rules.yaml` ), on the Cluster tab under each node
and an alert at three weeks. The kubelet deletes unused images from 85%,
so a disk heading for 90% means the cleanup can't keep up. The USB stick
Prometheus writes to grows until its 30-day retention is reached, so it
gets no forecast before that. First reading: the workers' disks at 42-53
days, memory flat.

### How many of my alerts were real?

Every Monday morning the same image runs as a CronJob ( `alert-audit` )
and sends one more quiet message: the last 7 days of alerts, from
Prometheus' `ALERTS` series.

```
fired        how many times each alert started, and its longest run
short        runs over within 10 minutes: it stopped before I could act
noise        3 or more runs, half of them short: a longer for:, or no alert
on for days  a day or more: fixed, or it teaches me to ignore it
phone        messages that actually arrived ( after grouping and
             inhibition ), counted by alert-diagnostics itself
```

Whether an alert needed action is the part no query knows; the report is
the list to go through with that question.

### Postmortems that start themselves

Fifteen minutes after a critical alert is over, a CronJob
( `incident-timeline`, the same image ) writes the timeline of a
postmortem draft: from two hours before to half an hour after, every alert
that fired and resolved, cordons and NotReady nodes, what the status
checker saw down, rollouts ( new ReplicaSets ), pod restarts and the
commits to this repo. All from Prometheus and the GitHub API: Kubernetes
events are gone after an hour, usually before anyone writes anything.

The draft goes to the private repo, because it has exact times. The
summary, the cause and the actions are still mine to write; the reviewed
version lands in [postmortems/](postmortems/).

### How old is each secret?

Every credential the cluster and its tooling use is in an inventory in
the private repo: what it is, where it lives, when it expires, when it
last changed, how to rotate it, and now how often it should
( `rotate_every`: 30, 180 or 365 days, or never ). No values in it.

```
render    credentials/render.py turns the inventory into rules: expiry
          ( 30 and 7 days before ) and age ( CredentialRotationDue when one
          is older than its rule; one whose age nobody knows counts as due )
auto      what no person ever needs rotates itself: phone-actions' signing
          key, monthly, by the same image as a CronJob ( new key into the
          Secret, a restart, the time into a ConfigMap ). It isn't in git or
          anywhere outside the cluster any more. alert-diagnostics exports
          its change time as the same series, so one rule covers both;
          CredentialRotationMissing if that time stops coming
by hand   passwords and tokens a person keeps a copy of ( Grafana, the
          Cloudflare token ) are not rotated automatically: that would leave
          the copies stale. They page when due, and the runbook says how
```

### Real user monitoring

Every other SLO here is measured at the server. These come from the
visitors' browsers: the status page measures how it loaded for whoever
opened it, the Core Web Vitals, and sends three numbers when the tab is
hidden ( `frontend/src/rum.js`, `backend/rum.go` ):

```
collect  web-vitals in the browser: LCP ( main content shown ), INP ( a
         click answered ), CLS ( layout jumps ); a chunk of its own,
         fetched after the page has loaded, so measuring doesn't slow it
send     one sendBeacon as text/plain ( no CORS preflight ) to POST
         /api/rum; no cookie, no id, nothing about the visitor
count    histograms in status-api, with Google's "good" limits as bucket
         edges; only the real page's origin counts ( a preview would skew
         it ), impossible values are dropped and counted as dropped
SLO      slo/rum.yaml: 90% of page views within 2.5 s LCP and 200 ms INP,
         30 days; no alerts ( a few dozen views a day ), shown on the page
```

The performance budget caught this change: 3.5 KB more JavaScript, fetched
after load. It went in with the `perf-budget-accepted` label, which the
budget's comment records.

### What I still do by hand

GitOps means changes go through git, but some still don't: a `kubectl
rollout restart`, a deleted Job, a patched Secret while debugging. Those
are the toil worth counting, so the API server keeps an audit log of the
admin certificate and the phone's buttons, and nothing else ( Flux, the
controllers and the kubelets would bury it, and it lives on an SD card ):

```
log     k3s API server audit log, Metadata level ( who, what, when, from
        where; never a body, so never a Secret's value ); the policy is in
        the infra repo, k3s-config/
ship    audit-log-tail ( kube-system, on kube-master ) prints the file,
        Alloy takes it to Loki like any pod's log
count   alert-diagnostics reads Loki in 5-minute windows that follow each
        other exactly into hand_requests_total{verb, resource, user};
        Loki keeps 3 days, the weekly figure needs Prometheus's 30
alert   SecretReadByHand ( Loki ruler ): a person read a Secret through
        the API; a record, not an attack alarm
report  Monday's alert audit adds: changes outside Flux by resource, how
        many from the phone, how many Secret reads
```

Not a Loki recording rule writing to Prometheus: that needs Prometheus's
remote-write receiver, and every app allowed to query Prometheus could
then write to it too.

### A performance budget on every pull request

A PR that changes `backend/` or `frontend/` gets a comment with how much
slower or heavier it makes things than main
( `.github/workflows/perf-budget.yml`, `loadtest/perf-budget/` ):

```
api   status-api built from main and from the PR, run on the same runner
      against the same data ( the live /api/status JSON, recorded
      Prometheus answers ), k6 at 200 requests/s in turns, three rounds;
      red when an endpoint's p95 is 25% and 2 ms worse, or a request fails
web   the front end built from both, gzipped; red over 10% and 2 KB more
```

Measuring both builds on one machine in the same minutes is what makes a
shared CI runner usable for this: its speed changes from run to run, the
difference between the two doesn't. Checked: a binary against itself stays
within 0.3 ms, and 5 ms added to one handler shows as +246%.

### Pull request previews

A pull request labelled `preview` that changes `frontend/` gets its own
copy of the status page at `https://pr-<n>-status.smega.eu`, live a few
minutes after each push and deleted when the PR closes:

```
build    .github/workflows/preview.yml: the same build as main ( Trivy gate,
         signed, SBOM and provenance ), into registry.smdoes.eu/raspberry-preview/
         as pr-<n>-<head sha>, then a comment on the PR with the link
deploy   previews/: the Flux Operator's ResourceSet lists the labelled PRs
         every 5 min and keeps a namespace preview-pr-<n> per PR ( quota of
         1 pod, at most 2 previews ), applied by a ServiceAccount limited to
         those kinds, not the operator's cluster-admin
check    image-policies/raspberry-preview.yaml: signed by build-image.yml for
         a pull request of this repo; a ValidatingAdmissionPolicy refuses
         preview images in any namespace not labelled smega.eu/preview=true
edge     a *.smega.eu record to the VPS, which sends pr-*-status hosts to
         Kong and drops every other unknown host
```

The preview is the page only, reading the live status API. PRs from forks
are skipped: GitHub gives them no secrets. The registry deletes preview
images after 14 days.

### Delivery metrics (DORA)

The Cluster tab shows the four DORA metrics for status-web, computed by
status-api (`backend/dora.go`) from data that already exists, nothing
entered by hand:

```
deploy             a build that reached the live version: the first
                   status-web-primary pod running its tag (or, for builds
                   from before the canary, the first pod), from
                   kube-state-metrics (kube_pod_created + the image tag)
lead time          median from the commit (GitHub API, by the sha in the
                   tag main-<build time>-<sha>) to that pod
change failure     a canary Flagger rolled back (flagger_canary_status 2),
                   over all finished changes
time to restore    median from a failed release's start to its rollback
```

The window is 30 days, as long as Prometheus keeps history. Only
status-web goes through the canary, so only its releases count; platform
changes (Kong, k3s upgrades) that went wrong are in the incident log
instead. Commit dates come from one listing of the window's commits (a page
of 100), fetched again only when a deploy's commit isn't in it yet: the
home IP shares GitHub's 60 unauthenticated requests an hour with
everything else, and one request per commit used them up on the first
day.

## Game days, in public

The status page has a Game days tab: every time I broke the cluster on
purpose, what visitors would have seen, what it found and what changed
because of it ( `content/game-days.json`, loaded at runtime like the
incident log ). 13 scenarios and 29 runs so far; the node crash alone took
seven runs to pass, each finding the next layer. The scripts and the raw
results, with exact times, are in my private infra repo.

## One client can't take it down for everyone

Every request reaches Kong from the VPS, so Kong saw one client. The
VPS's nginx now passes the real address ( from Cloudflare ) in
`X-Client-IP`, which it sets itself, and a global Kong plugin limits each
client to about 100 requests a second ( `kong/rate-limit.yaml` ).

Game day 2026-11-29, one client at 800 requests a second on the status API
for a minute, a visitor loading the page through Cloudflare every second:

```
                 client                       API pods    visitor p95
before           nearly all answered,         0.47 cores  1.4 s
                 p95 2.1 s
after            41,345 x 429 in 171 ms,      0.06 cores  0.38 s
                 6,656 answered
```

The visitor's normal p95 is about 0.4 s: after the limit, the flood didn't
show at all.

## Sick nodes drain themselves

Twice a slow SD card left a Pi Ready and useless ( incident log,
2026-11-23 and 2026-11-26 ): the kubelet reported fine, containers took
minutes to start or never did, and Kubernetes moved nothing, because it
only moves pods off a node that stops reporting. Both times I drained it
by hand.

```
detect    Node Problem Detector ( every node ): 10 fsynced 4 KB writes
          every 5 min; 4 rounds in a row over 100 ms -> SDCardSlow=True
act       node-remediator ( Go, on kube-master ): cordon, evict like
          kubectl drain, PDBs honoured
heal      4 rounds under 50 ms -> condition False; 15 min later uncordon
tell      NodeAutoCordoned to the phone, Events and annotations on the node
```

What it won't do: touch the control plane, hold more than one node, act
when another node is cordoned or NotReady, leave fewer than two healthy
workers, move pods whose volume is on that node ( they would only wait in
Pending ), or cordon the same node again within 6 hours of letting it go.
It reads node conditions, not Prometheus: on 2026-11-23 the service that
reported pod states ran on the sick node. Details and the game day:
[runbooks/NodeAutoCordoned.md](runbooks/NodeAutoCordoned.md).

## When the whole cluster is gone

The status page runs on the cluster it reports on, so a power cut or a
dead home line took the page with it. Visitors go through a VPS first
( Cloudflare -> nginx on the VPS -> Tailscale -> Kong on every node ), and
that VPS now keeps a stand-in:

```
every minute   status-fallback.py on the VPS asks the nodes for /api/status
               directly ( not through its own nginx ) and keeps the answer
no answer      it checks every service itself, through Cloudflare, and
               writes a static page: what the VPS sees now, and the last
               state the cluster reported
nginx          502/503/504 from the cluster -> that page, as a 503 with
               X-Status-Fallback: 1; it reloads every minute and is the
               real page again as soon as the cluster answers
```

It stays a 503 on purpose: the outside probe, the browser check and search
engines still see an outage. The VPS side is in Puppet
( puppet-production, `sm_manage::k3s` ), not here.

Game day 2026-11-28 ( every packet from the VPS to the nodes dropped for
3 minutes ): the stand-in after 12 s, the VPS's own checks on it after
84 s ( 1 down, 5 up: the dashboard runs on the cluster ), no request that
got neither page, the real page back 1 s after the packets flowed again.

## Logs and traces

`observability/` (Flux, `clusters/home/observability.yaml`):

```
pods' stdout --(Kubernetes API)--> Alloy --> Loki (3 days)
Kong, status-api, checker --(OTLP)--> Alloy --> Tempo (24 h)
                                  Grafana: Prometheus, Loki, Tempo
```

- **Alloy** is one pod, not a DaemonSet: it reads every pod's log through
  the API (`loki.source.kubernetes`), so it needs no hostPath and no root,
  and four copies would cost ~300 MB on the Pis. A line with
  `trace_id=<32 hex>` gets that id as structured metadata (not a label:
  one value per request).
- **status-api** starts a span per request (not `/healthz`) and child
  spans for its calls to Prometheus and GitHub; it logs only failed
  (4xx/5xx) and slow (250 ms+) requests, each line with the trace id. **The checker** makes one trace per run, a span
  per site with the HTTP request under it; a failed check's line carries
  the trace id. Both export only when `OTEL_EXPORTER_OTLP_ENDPOINT` is set.
- **Kong** starts the trace: a global opentelemetry plugin
  ( `kong/tracing.yaml` ) makes a span for each request and its upstream
  call and passes a W3C traceparent on, so status-api's spans sit under
  the gateway's. Every request is traced, ~9000 a day.
- **Exemplars:** status-api's `status_api_request_duration_seconds`
  ( `/metrics/requests`, OpenMetrics ) carries a trace id per bucket;
  Prometheus keeps them ( `exemplar-storage` ). On the Grafana dashboard
  "status-api requests" a dot on the latency chart is one request, and
  clicking it opens its trace.
- **Grafana** (`monitoring/kube-prometheus-stack-values.yaml`): a log line
  links to its trace, a trace to the log lines with its id.
- Loki and Tempo run as single processes on kube-slave1/3 (not the
  master, which carries Prometheus, and not kube-slave2's slow SD card),
  all three under Pod Security `restricted`.

## Pod Security

`public-demo` and `public-dashboard` enforce Pod Security `restricted`
(`deployments/00-namespaces.yaml`): no pod there runs as root, adds a
capability, escalates privileges or runs without the runtime's seccomp
profile. What that took:

- the Go and Python images run as a fixed numeric user set in the
  manifest (the kubelet can't check `runAsNonRoot` against a user name);
- the nginx images run the official image as its nginx user (uid 101),
  pid and temp files in `/tmp` (an emptyDir; the root filesystem is
  read-only). Not `nginx-unprivileged`: it was a release behind with a
  CRITICAL CVE, and the CI's Trivy gate stopped the build;
- port 80 stays: the pods lower the unprivileged port range with the safe
  sysctl `net.ipv4.ip_unprivileged_port_start=0`, so no Service or route
  changed;
- pods that never call the Kubernetes API don't get a ServiceAccount
  token.

A CIS benchmark (kube-bench, k3s profile) run in a pod reports most
control-plane checks as failed on k3s: the profile reads the flags from
`journalctl`, which the image doesn't have. Checked on the host instead,
they pass (anonymous auth off, Node+RBAC, NodeRestriction, profiling off,
kubelet read-only port closed). Falco isn't running: the Raspberry Pi
kernel has no BTF, so its eBPF driver can't load without being compiled
for every kernel update.

## Requests from measured usage

Requests and limits were set by guess, and some by nobody: Prometheus and
Grafana had none, so the scheduler counted kube-master as nearly empty
while it was the busiest node. On 2026-11-21 every container was measured
against its settings ( `tools/resource-report.py`: CPU p95 over 36 hours
without load tests, memory peak over 7 days, throttling ):

```
found   tempo OOM-killed twice at its limit; alloy at 93% of its limit;
        the policy webhook at 85%; the status checker throttled through
        every run ( 67 s, now 21 s ); Flux reserving ~600m CPU for
        controllers using 2-35m; Alertmanager reserving 200Mi each for 33Mi
rule    CPU request ~ p95, memory request ~ peak + 15%, memory limit ~2x
        peak; CPU limits kept ( the load test set them ) unless normal
        running is throttled; no memory limit on Prometheus
```

kube-master's requested memory went from 7% to 42% of the node ( it uses
75% ). The public pages kept their CPU requests: their HPAs scale on a
percentage of them. CoreDNS and metrics-server are k3s's own manifests.
The Kong gateways rolled through the change with 0 failed requests
( 265, one a second, through Cloudflare ).

## Every running image, rescanned daily

CI scans each of my images when it's built, but an image that was clean
two weeks ago can be hit by a CVE published since, and the charts' images
( Kong, Prometheus, Grafana, ... ) were never scanned here at all. The
Trivy Operator ( `trivy-operator/` ) scans every running image, current
revisions only, and lets each report expire after a day, so it rescans
daily against that day's database.

Sized for the Pis: vulnerabilities only, fixable HIGH and CRITICAL only,
one scan at a time against one Trivy server that holds the database
( in an emptyDir, so no volume pins it to a node's SD card ), and scan
jobs anywhere but the node with the slow card. Neither runs next to
CoreDNS: there is only one, and the first database unpack saturated the
SD card on its node and starved it, so DNS failed cluster-wide for about
15 minutes ( 2026-11-22 ). A required anti-affinity keeps them apart in
both directions. The
chart's fixed liveness probe killed the server while it was still
unpacking the database on a Pi, so a post-renderer adds a startup probe.

`ImageVulnerabilityFixable` warns when one of my images has a fixable
HIGH or CRITICAL ( a rebuild or a bump fixes it ); a chart's image with a
fixable CRITICAL is only an info alert, since only an upstream release
fixes it and Renovate opens that PR. The first scan found 5 HIGH in the
status checker, partly inside pip's own vendored packages ( pip is gone
from that image now ), and an Alpine libxml2 in two web images; all
fixed before the alert went live.

The status page's **Supply chain** tab ( `#supply-chain`, status-api's
`/api/supply-chain`, `backend/supplychain.go` ) shows every own image that
runs, by digest: build date, the commit it came from, where it runs,
whether admission checked its signature, SBOM and provenance there, and
its fixable CVEs. From Prometheus only: kube-state-metrics for what runs,
the Trivy Operator's metrics for what is wrong with it.

## Network policies: default deny

Until 2026-11-21 any pod could reach any pod. A test pod labelled like
the whoami demo, standing in for a compromised page, reached Prometheus,
Loki, Grafana, the Kubernetes API, a kubelet and the LAN router. Now the
public namespaces ( `public-demo`, `public-dashboard`, and every PR
preview ) deny everything by default and allow only what each app needs
( `deployments/16-network-policies.yaml`, enforced by k3s's built-in
kube-router ):

```
in    Kong gateways -> the public pages; Flagger's loadtester -> the canary;
      Prometheus -> status-api metrics; dashboard-web -> dashboard-backend
out   DNS for all; per app only Prometheus, Alloy, the API server, and
      HTTPS to the internet ( private ranges excluded )
```

The same test pod reaches nothing now, not even the internet; status-api
reaches exactly Prometheus, Alloy and HTTPS. `monitoring`, `observability` and `kong` deny
ingress by default too ( their `network-policies.yaml` ): only their own
pods, Prometheus, the API server and the known clients get in, so a pod
anywhere else can't read Prometheus, Loki or Alertmanager, or reach Kong's
admin API. Their egress stays open: Prometheus scrapes every namespace
and node. The site, the checker, the
error budget policy, scraping, traces and the canary smoke test were each
checked under the policies before they went into git.

## Readonly dashboard: what it can and can't see

`public-dashboard-sa` (the dashboard backend's service account) is granted a
`ClusterRole` with `get/list/watch` on a fixed set of resource types (pods,
services, deployments, nodes, jobs, RBAC objects, etc) -- deliberately
**excluding Secrets**. A public readonly dashboard has no legitimate reason to
read Secret contents, and since this is a ClusterRole (not namespace-scoped),
including it would let the dashboard's own token read every Secret on the
cluster. See `deployments/09-dashboard-readonly-rbac.yaml`.

## GitOps (Flux)

The cluster runs [Flux](https://fluxcd.io) and follows the `main` branch of
this repo: a commit is a deploy, nothing gets `kubectl apply`'d by hand.

```
clusters/home/
  flux-system/   Flux itself (pinned install.yaml) + "follow this repo"
  monitoring.yaml  -> ./monitoring          (HelmReleases, PV)
  kong.yaml        -> ./kong                (Kong HelmRelease)
  kured.yaml       -> ./kured               (automatic node reboots)
  system-upgrade.yaml -> ./system-upgrade   (k3s patch upgrades)
  image-automation.yaml -> ./image-automation (new image tags -> git)
  policy-controller.yaml -> ./policy-controller, ./image-policies
                                            (image signature checks)
  apps.yaml        -> ./deployments         (after monitoring)
                    -> ./pi-temp-led/deployments
  private.yaml     -> a private repo        (probes with private hostnames)
  notifications.yaml  failed reconciles -> ntfy (same topic as the alerts)
```

Secrets live in the private repo, encrypted with SOPS + age; Flux decrypts
them. Only two are made by hand, because Flux needs them before it can read
anything: the age key and the private repo's deploy key.

**Rebuild test (2026-11-18):** an empty k3s (in Docker, same version, 4
nodes), those two Secrets, then Flux from this repo: every Kustomization and
HelmRelease Ready and every Deployment available after **9.6 minutes**. Only
the hardware-bound parts stay down (the GPIO LED driver, Prometheus's
USB-stick volume). The first run never got there: the `kong` and `monitoring`
namespaces and two charts' CRDs existed only on the live cluster (now in
git: Namespace manifests, `install.crds: Create`), and failed applies
waited their 30-minute interval (now `retryInterval: 1m`).

The status ConfigMap is seed-only (`kustomize.toolkit.fluxcd.io/ssa:
IfNotPresent`): the checker owns its data, Flux only creates it if missing.

Everything public-facing runs at least 2 replicas spread over two Pis, with
a PodDisruptionBudget (`deployments/13-disruption-budgets.yaml`), so a node
drain or reboot never takes a site down.

To run your own copy without Flux: install the charts in `monitoring/` and
`kong/` with helm (same values files), then `kubectl apply -k deployments/`.

Notes for your own copy:
- `11-status-slo-alerts.yaml` and `12-cert-expiry.yaml` need
  kube-prometheus-stack (the ServiceMonitor/PrometheusRule/Probe CRDs, and a
  Prometheus selecting `release: grafana` - change the label to your release
  name). They alert on the page's own SLO (99.5% over 30 days) with
  multi-window, multi-burn-rate rules, on the checker going stale, and on TLS
  certificates close to expiry.
- `07-gateway.yaml` uses `gatewayClassName: kong` (the Helm chart in
  `kong/kong-values.yaml`) and lives in the `kong` namespace the Kong release
  creates. Change the class if you run another Gateway API implementation.
- The dashboard needs a `dashboard-secrets` Secret (`mongo_uri`,
  `jwt_secret`), created separately.
- The Gateway only accepts HTTPRoutes from namespaces labelled
  `expose-via-public-gateway: "true"` (see `00-namespaces.yaml`), so a new
  public app means labelling its namespace, not touching the Gateway.

## Configuring which services the status page checks

`cron/check_status.py` ships with a default `name -> url` map. Override it
without rebuilding the image by setting `STATUS_TARGETS_JSON` on the
CronJob's container to a JSON object of the same shape.
