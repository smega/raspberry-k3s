# pi-temp-led

Two RGB LEDs per Raspberry Pi node. The first shows its own CPU load: blue
when idle, red when busy (or CPU temperature, with `LED_SOURCE=temp`). The
second shows what the cluster thinks of the node: fine, a warning or
critical alert, a game day or canary, cordoned (see "The second LED"
below). Runs as a Kubernetes DaemonSet, so plugging a new Pi into the
cluster is the only setup step -- one pod per node, each watching and
lighting up only its own hardware.

Rebuilt from a ~2018-2019 experiment on the same 4-Pi cluster (the original
scripts drove the LED off CPU load too; this version adds a calmer
blue-to-red gradient and an optional temperature mode).

## Hardware

The first LED: common-cathode (or common-anode, see below) RGB LED, wired to:

| Color | BCM pin |
|---|---|
| Red | 12 |
| Green | 16 (unused by the color logic, wired for completeness) |
| Blue | 20 |

Override pins with `LED_RED_PIN` / `LED_GREEN_PIN` / `LED_BLUE_PIN` if wired
differently. If your LED is common-anode, set `LED_COMMON_ANODE=1` (inverts
every duty cycle) instead of rewiring.

## Wiring self-test

On every start (and restart), each pod steps its LED through red -> green ->
blue -> off, 3s each (`LED_SELFTEST_SECONDS`, 0 disables it), logging which
BCM pin it's driving at each step. Useful for confirming per-node that the
LED is actually wired to the pins the config claims - watch the physical
LED on each Pi against:

```sh
kubectl -n cpu-led logs -l app=pi-temp-led --prefix | grep selftest
```

## How the color is picked

Default (`LED_SOURCE=load`): reads whole-node CPU utilisation from
`/proc/stat` every second (`LED_POLL_SECONDS`), smooths it
(`LED_LOAD_SMOOTHING`, 0..1, default 0.35, higher reacts faster), and blends
blue -> red. These Pis idle at 1-10% CPU, so the default `LED_LOAD_CURVE=sqrt`
stretches the low end: 4% load is already 20% red, 25% is half-way, and only
100% is full red. `LED_LOAD_CURVE=linear` maps load straight to color.

`LED_SOURCE=temp`: reads `/sys/class/thermal/thermal_zone0/temp` and blends
blue -> red between `LED_TEMP_MIN_C` (default 35, full blue at/below) and
`LED_TEMP_MAX_C` (default 75, full red at/above).

No green component either way: it's a straight two-color gradient, not a
traffic-light scheme.

## The second LED: what the cluster thinks of this node

A second RGB LED per node, on BCM 18/23/24 (`STATE_LED_RED_PIN` /
`STATE_LED_GREEN_PIN` / `STATE_LED_BLUE_PIN`; `STATE_LED=0` turns it off).
On the header that's pins 12, 14 (GND), 16 and 18: the same red, ground,
green, blue order as the first LED's pins 32-38, ten pins further up, so
both LEDs plug in the same way round.

| Colour | Means |
|---|---|
| red, blinking | the node is NotReady, or a critical alert is about it |
| amber | a warning alert is about it |
| purple, pulsing | a game day or a canary is running on it |
| blue | cordoned: kured, node-remediator or by hand |
| dim green | fine |
| dim white | the pod can't reach the API: it doesn't know |

First match wins, top to bottom. An alert is "about" a node when its `node`
label names it or its `instance` is the node's own address (node-exporter,
kubelet); silenced and inhibited alerts don't count, and info-level ones
don't light anything. A game day is the node annotation `smega.eu/game-day`,
which the game-day scripts set while they run; it comes before blue because
a drain test cordons the node. The policy is `decide()` in
`app/node_state.py`, tested in `tests/` (the Dockerfile runs them, so a
failing test fails the image build).

Every 15 s it reads its own Node, the Flagger canaries in progress and their
pods on this node (read-only RBAC, `deployments/02-rbac.yaml`), and the
active alerts from Alertmanager (`monitoring/network-policies.yaml` lets it
in).

Both LEDs are also exported for Prometheus on `:9105/metrics`
(`METRICS_PORT`, 0 turns it off; scraped by `deployments/03-podmonitor.yaml`,
with a `node` label): `pi_led_state{state="..."}`, 1 for the state the LED
shows and 0 for the others, and `pi_led_cpu_blend`, the first LED's blue
(0) to red (1) blend. The status page draws its two dots per Pi from these.
Only the state name leaves the pod, never the reason, which can name an
alert or a canary.

Between 23:00 and 07:00 UK time both LEDs run at 15% (`LED_NIGHT_FROM`,
`LED_NIGHT_TO`, `LED_NIGHT_LEVEL`). The wiring self-test steps both LEDs
through red, green, blue together.

## Deploying

Flux applies `deployments/` ( `kubectl apply -k deployments/` by hand ).

Needs `/dev/gpiomem` and real hardware on every node, so the container runs
`privileged: true` -- it's the simplest reliable way to get GPIO access
from inside a pod, and this workload is cluster-internal only (no network
exposure). Its service account can only read nodes, pods, deployments and
canaries, for the state LED.

Logs per node (handy for checking a specific Pi without plugging in a
monitor):

```sh
kubectl -n cpu-led logs -l app=pi-temp-led --prefix
```

## GPIO library note

Uses [`rpi-lgpio`](https://pypi.org/project/rpi-lgpio/), a drop-in
replacement for `RPi.GPIO` built for the gpiochip-based driver Raspberry Pi
OS Bookworm ships -- classic `RPi.GPIO` pokes BCM registers directly via
`/dev/gpiomem` and can misbehave on Bookworm kernels. If your nodes run an
older OS (Buster/Bullseye) and this doesn't work, swap `rpi-lgpio` for
`RPi.GPIO` in `app/requirements.txt`; the code imports `RPi.GPIO` either
way, so nothing else changes.

Runs on Raspberry Pi OS Bookworm (64-bit) on all four nodes of the cluster
this was built for.
