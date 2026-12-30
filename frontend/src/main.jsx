import { h, render } from 'preact'
import { useEffect, useMemo, useState } from 'preact/hooks'

// Status palette (fixed, never themed) - good/critical for the checks; the
// node-state LED adds amber for its warning state.
const GOOD = '#0ca30c'
const CRITICAL = '#d03b3b'
const WARNING = '#c98500'

const SURFACE = '#fcfcfb'
const PAGE = '#f9f9f7'
const INK_PRIMARY = '#0b0b0b'
const INK_SECONDARY = '#52514e'
const INK_MUTED = '#898781'
const BORDER = 'rgba(11,11,11,0.10)'

function Card({ children }) {
  return (
    <div
      style={{
        background: SURFACE,
        border: `1px solid ${BORDER}`,
        borderRadius: '12px',
        padding: '20px',
      }}
    >
      {children}
    </div>
  )
}

// Caps the strip at a fixed number of bars regardless of how many raw
// checks came back, so the strip always fits its card instead of
// overflowing into the next one. A bucket is "down" if any check inside
// it was down.
const HISTORY_BARS = 48

function downsample(history) {
  if (history.length <= HISTORY_BARS) return history
  const bucketSize = history.length / HISTORY_BARS
  const bars = []
  for (let i = 0; i < HISTORY_BARS; i++) {
    const start = Math.floor(i * bucketSize)
    const end = Math.floor((i + 1) * bucketSize) || start + 1
    const bucket = history.slice(start, end)
    const failed = bucket.find((h) => !h.ok)
    bars.push({ t: bucket[bucket.length - 1].t, ok: !failed, error: failed?.error })
  }
  return bars
}

function HistoryStrip({ history }) {
  if (!history || history.length === 0) {
    return <div style={{ fontSize: '12px', color: INK_MUTED }}>No checks recorded yet.</div>
  }
  const bars = downsample(history)
  return (
    <div style={{ display: 'flex', gap: '2px', height: '22px', width: '100%' }}>
      {bars.map((h, i) => (
        <div
          key={i}
          title={`${h.t}: ${h.ok ? 'up' : `down${h.error ? ` (${h.error})` : ''}`}`}
          style={{
            flex: '1 1 0',
            minWidth: 0,
            height: '100%',
            borderRadius: '2px',
            background: h.ok ? GOOD : CRITICAL,
          }}
        />
      ))}
    </div>
  )
}

// The budget is sized for the full window, so the 30-day uptime is only
// shown once there are 30 days of data; before that it would look like a
// missed SLO after a single failed check.
function ErrorBudget({ slo }) {
  const left = slo.budgetRemainingPercent ?? 0
  const exhausted = left <= 0
  const minutesLeft = Math.max(0, slo.budgetMinutes - slo.budgetUsedMinutes)
  const windowFull = slo.daysOfData >= slo.windowDays
  return (
    <div style={{ marginTop: '14px' }}>
      <div style={{ display: 'flex', justifyContent: 'space-between', gap: '8px', fontSize: '12px', color: INK_SECONDARY, marginBottom: '4px' }}>
        <span>Error budget</span>
        <span style={{ color: exhausted ? CRITICAL : INK_SECONDARY }}>
          {left.toFixed(0)}% left
          <span style={{ color: INK_MUTED }}>
            {' '}
            · {Math.round(minutesLeft)} of {Math.round(slo.budgetMinutes)} min
          </span>
        </span>
      </div>
      <div style={{ height: '6px', borderRadius: '3px', background: BORDER, overflow: 'hidden' }}>
        <div style={{ width: `${Math.min(100, left)}%`, height: '100%', background: exhausted ? CRITICAL : INK_SECONDARY, borderRadius: '3px' }} />
      </div>
      <div style={{ fontSize: '11px', color: INK_MUTED, marginTop: '4px' }}>
        SLO {slo.targetPercent}% over {slo.windowDays} days ·{' '}
        {windowFull && slo.uptimePercent != null
          ? `${slo.uptimePercent}% actual`
          : `${slo.daysOfData} of ${slo.windowDays} days of data so far`}
      </div>
    </div>
  )
}

function ServiceCard({ s }) {
  const statusColor = s.ok ? GOOD : CRITICAL
  const statusLabel = s.ok ? 'Operational' : 'Down'

  return (
    <Card>
      <div style={{ display: 'flex', alignItems: 'baseline', justifyContent: 'space-between', gap: '10px', marginBottom: '8px' }}>
        <a
          href={s.url}
          target="_blank"
          rel="noreferrer"
          style={{ fontWeight: 600, fontSize: '15px', color: INK_PRIMARY, textDecoration: 'none' }}
        >
          {s.name}
        </a>
        {/* Identity comes from the dot, not the text color - text stays a plain ink token. */}
        <div style={{ display: 'flex', alignItems: 'center', gap: '6px', fontSize: '13px', color: INK_SECONDARY, whiteSpace: 'nowrap' }}>
          <span style={{ width: '8px', height: '8px', borderRadius: '50%', background: statusColor, display: 'inline-block' }} />
          {statusLabel}
        </div>
      </div>

      <div style={{ fontSize: '12px', color: INK_MUTED, marginBottom: '12px' }}>
        {s.uptimePercent != null ? `${s.uptimePercent}% uptime (24h)` : 'Collecting data…'}
        {s.latencyMs != null && ` · ${s.latencyMs}ms`}
      </div>

      <HistoryStrip history={s.history} />

      {s.slo && <ErrorBudget slo={s.slo} />}
    </Card>
  )
}

// Same scale as the RGB LED on each Pi (pi-temp-led, LED_SOURCE=load):
// blue when idle, red at full CPU load, blended on a square-root curve so the
// 1-10% these Pis usually sit at still shows as visible color. Endpoints are
// softened versions of the LED's pure blue/red so they read on a light page.
const LED_COLD = [42, 111, 219]
const LED_HOT = [208, 59, 59]

function ledColor(cpuPercent) {
  const f = Math.sqrt(Math.min(1, Math.max(0, cpuPercent / 100)))
  const [r, g, b] = LED_COLD.map((v, i) => Math.round(v + (LED_HOT[i] - v) * f))
  return `rgb(${r}, ${g}, ${b})`
}

function formatUptime(seconds) {
  if (seconds == null) return '-'
  const d = Math.floor(seconds / 86400)
  const h = Math.floor((seconds % 86400) / 3600)
  if (d > 0) return `${d}d ${h}h`
  const m = Math.floor((seconds % 3600) / 60)
  return `${h}h ${m}m`
}

function formatGiB(bytes) {
  return (bytes / 1024 ** 3).toFixed(1)
}

// Each node card ends with all three 24h charts stacked, sharing one
// "24h ago ... now" axis line underneath.
const CHARTS = [
  { key: 'tempHistory', label: 'Temperature', unit: ' °C' },
  { key: 'cpuHistory', label: 'CPU', unit: '%' },
  { key: 'memHistory', label: 'Memory', unit: '%' },
]

function Sparkline({ label, points, unit }) {
  const header = (range) => (
    <div style={{ display: 'flex', justifyContent: 'space-between', fontSize: '11px', color: INK_MUTED, marginBottom: '2px' }}>
      <span>{label}</span>
      <span>{range}</span>
    </div>
  )
  if (!points || points.length < 2) {
    return (
      <div style={{ marginBottom: '8px' }}>
        {header('no history yet')}
      </div>
    )
  }
  const W = 240
  const H = 26
  const vals = points.map((p) => p.v)
  const lo = Math.min(...vals)
  const hi = Math.max(...vals)
  const span = hi - lo || 1
  const d = points
    .map((p, i) => {
      const x = (i / (points.length - 1)) * W
      const y = H - 2 - ((p.v - lo) / span) * (H - 4)
      return `${i === 0 ? 'M' : 'L'}${x.toFixed(1)},${y.toFixed(1)}`
    })
    .join(' ')
  return (
    <div style={{ marginBottom: '8px' }}>
      {header(`${lo.toFixed(1)}-${hi.toFixed(1)}${unit}`)}
      <svg viewBox={`0 0 ${W} ${H}`} preserveAspectRatio="none" style={{ width: '100%', height: `${H}px`, display: 'block' }}>
        <path d={d} fill="none" stroke={INK_SECONDARY} stroke-width="1.5" vector-effect="non-scaling-stroke" />
      </svg>
    </div>
  )
}

function Meter({ label, percent, detail }) {
  return (
    <div style={{ marginBottom: '10px' }}>
      <div style={{ display: 'flex', justifyContent: 'space-between', fontSize: '12px', color: INK_SECONDARY, marginBottom: '4px' }}>
        <span>{label}</span>
        <span>
          {percent != null ? `${percent.toFixed(0)}%` : '-'}
          {detail && <span style={{ color: INK_MUTED }}> · {detail}</span>}
        </span>
      </div>
      <div style={{ height: '6px', borderRadius: '3px', background: BORDER, overflow: 'hidden' }}>
        <div style={{ width: `${Math.min(100, percent ?? 0)}%`, height: '100%', background: INK_SECONDARY, borderRadius: '3px' }} />
      </div>
    </div>
  )
}

// The Pi's second RGB LED: what the cluster thinks of it ( pi-temp-led,
// node_state.py ). Same order and colours as the LED, softened for a light
// page; the motion classes are in index.html.
const STATE_LED = {
  critical: { color: CRITICAL, label: 'Critical', motion: 'led-blink', title: 'Not ready, or a critical alert about this Pi' },
  warning: { color: WARNING, label: 'Warning', title: 'A warning alert about this Pi' },
  experiment: { color: '#8b45d6', label: 'Experiment', motion: 'led-pulse', title: 'A game day or a canary release is running on this Pi' },
  maintenance: { color: `rgb(${LED_COLD.join(', ')})`, label: 'Cordoned', title: 'Taken out of scheduling: a reboot (kured), the node-remediator or by hand' },
  ok: { color: GOOD, label: 'Fine', title: 'Ready, no alerts about it, no game day, canary or cordon' },
  unknown: { color: INK_MUTED, label: 'Unknown', title: "The LED can't reach the cluster, so it doesn't know" },
}

// The state LED's colours explained, in decide()'s order ( first match wins ).
const LED_STATE_LEGEND = [
  ['critical', '( blinking red ): broken now. The Pi has dropped out of the cluster, or a critical alert is about it, such as its root filesystem going read-only.'],
  ['warning', '( amber ): needs a look soon, but still works. A warning alert is about it: its SD card is slowing down, its disk or memory will run out within days at the current rate, its clock has drifted.'],
  ['experiment', '( pulsing purple ): a game day or a canary release is running on it.'],
  ['maintenance', '( blue ): cordoned, so no new pods go there: a reboot for updates, an automatic repair, or by hand.'],
  ['ok', '( green ): ready, no alerts about it, no game day, canary or cordon.'],
]

function nodeState(n) {
  if (!n.reachable) return { color: CRITICAL, label: 'Unreachable', motion: 'led-blink', title: 'Prometheus gets no answer from this Pi' }
  if (n.ledState && STATE_LED[n.ledState]) return STATE_LED[n.ledState]
  if (!n.ready) return { color: CRITICAL, label: 'Not ready', motion: 'led-blink' }
  return { color: GOOD, label: 'Ready' }
}

function LedDot({ color, size, motion, title }) {
  return (
    <span
      class={motion}
      title={title}
      style={{
        width: `${size}px`,
        height: `${size}px`,
        borderRadius: '50%',
        flexShrink: 0,
        display: 'inline-block',
        background: color,
        boxShadow: color !== INK_MUTED ? `0 0 6px ${color}` : 'none',
      }}
    />
  )
}

// "11/2017" ( sysfs ) -> "Nov 2017"
function formatCardDate(md) {
  const [m, y] = md.split('/')
  const d = new Date(Date.UTC(Number(y), Number(m) - 1, 1))
  return Number.isNaN(d.getTime()) ? md : d.toLocaleDateString('en-GB', { month: 'short', year: 'numeric', timeZone: 'UTC' })
}

// When the card reaches 500 full writes at last week's rate: a month and
// year, or "not this decade" for the barely written ones.
function formatWearLimit(days) {
  if (days <= 0) return 'past 500x'
  if (days > 3650) return '500x not this decade'
  const d = new Date(Date.now() + days * 86400000)
  return `500x around ${d.toLocaleDateString('en-GB', { month: 'short', year: 'numeric', timeZone: 'UTC' })}`
}

function NodeCard({ n }) {
  const state = nodeState(n)
  return (
    <Card>
      <div style={{ display: 'flex', alignItems: 'baseline', justifyContent: 'space-between', gap: '10px', marginBottom: '10px' }}>
        <div style={{ display: 'flex', alignItems: 'center', gap: '8px', fontWeight: 600, fontSize: '15px', color: INK_PRIMARY }}>
          <LedDot
            size={12}
            color={n.cpuPercent != null ? ledColor(n.cpuPercent) : INK_MUTED}
            title="LED 1, CPU load: blue when idle, red when busy"
          />
          {n.name}
        </div>
        <div
          title={state.title}
          style={{ display: 'flex', alignItems: 'center', gap: '6px', fontSize: '13px', color: INK_SECONDARY, whiteSpace: 'nowrap' }}
        >
          <LedDot size={10} color={state.color} motion={state.motion} title={`LED 2, node state: ${state.title || state.label}`} />
          {state.label}
        </div>
      </div>

      {!n.reachable && (
        <div style={{ fontSize: '12px', color: INK_MUTED, marginBottom: '10px' }}>
          No live readings: this Pi is not answering. The charts show its last 24 hours.
        </div>
      )}

      <div style={{ display: 'flex', alignItems: 'baseline', gap: '8px', marginBottom: '14px' }}>
        <span style={{ fontSize: '24px', fontWeight: 600, color: INK_PRIMARY }}>
          {n.tempC != null ? `${n.tempC.toFixed(1)} °C` : '-'}
        </span>
        <span style={{ fontSize: '12px', color: INK_MUTED }}>CPU temp</span>
      </div>

      <Meter label="CPU" percent={n.cpuPercent} />
      <Meter
        label="Memory"
        percent={n.memPercent}
        detail={n.memUsedBytes != null && n.memTotalBytes != null ? `${formatGiB(n.memUsedBytes)} / ${formatGiB(n.memTotalBytes)} GiB` : null}
      />
      <Meter
        label="Disk"
        percent={n.diskUsedBytes != null && n.diskTotalBytes ? (100 * n.diskUsedBytes) / n.diskTotalBytes : null}
        detail={n.diskUsedBytes != null && n.diskTotalBytes != null ? `${formatGiB(n.diskUsedBytes)} / ${formatGiB(n.diskTotalBytes)} GiB` : null}
      />

      {(n.sdCardMade || n.sdCardFullWrites != null || n.sdCardSyncWriteMs != null) && (
        <div
          title="From a probe that writes the same small job to every card every 6 hours. Written: how many times the card's size has gone to its root filesystem; the card itself writes more. 500x: when it gets there at last week's write rate, the level the wear alert fires at. Speed can't be forecast: the card that failed on 2026-11-26 went from 10 ms to 1360 ms in a day."
          style={{ fontSize: '12px', color: INK_MUTED, margin: '4px 0 0' }}
        >
          {[
            n.sdCardMade && `SD card from ${formatCardDate(n.sdCardMade)}`,
            n.sdCardFullWrites != null && `written ${n.sdCardFullWrites}x`,
            n.sdCardSyncWriteMs != null && `${n.sdCardSyncWriteMs} ms per synced write`,
            n.sdCardWearLimitDays != null && formatWearLimit(n.sdCardWearLimitDays),
          ]
            .filter(Boolean)
            .join(' · ')}
        </div>
      )}

      {(n.diskFullDays != null || n.memLowDays != null) && (
        <div
          title="At the rate of the last week. The kubelet deletes unused images from 85% disk, so reaching 90% means the cleanup can't keep up."
          style={{ fontSize: '12px', color: INK_MUTED, margin: '4px 0 0' }}
        >
          {[
            n.diskFullDays != null && n.diskFullDays < 365 && `disk 90% in ~${n.diskFullDays} days`,
            n.memLowDays != null && n.memLowDays < 365 && `memory under 10% in ~${n.memLowDays} days`,
          ]
            .filter(Boolean)
            .join(' · ')}
        </div>
      )}

      <div style={{ display: 'flex', justifyContent: 'space-between', gap: '8px', fontSize: '12px', color: INK_MUTED, margin: '4px 0 14px' }}>
        <span>
          Load {n.load1 != null ? n.load1.toFixed(2) : '-'}
          {n.podsRunning != null && ` · ${n.podsRunning} pods`}
        </span>
        <span>Up {formatUptime(n.uptimeSeconds)}</span>
      </div>

      {CHARTS.map((c) => (
        <Sparkline key={c.key} label={c.label} points={n[c.key]} unit={c.unit} />
      ))}
      <div style={{ display: 'flex', justifyContent: 'space-between', fontSize: '11px', color: INK_MUTED }}>
        <span>24h ago</span>
        <span>now</span>
      </div>
    </Card>
  )
}

// Fixed facts about the hardware: node-exporter can't see the board model or
// what's plugged in, and none of this changes without someone at the shelf.
const HARDWARE = [
  ['Boards', '4 × Raspberry Pi 4 Model B'],
  ['CPU', 'Broadcom BCM2711, 4 × Cortex-A72 at 1.5 GHz per Pi'],
  ['Memory', '4 GB per Pi'],
  ['Storage', '32 GB microSD per Pi, no network storage'],
  ['Network', 'Gigabit Ethernet, Wi-Fi off'],
  ['Extras', 'Two RGB LEDs on each Pi, driven over GPIO: CPU load and node state'],
]

function formatSince(unixSeconds) {
  if (unixSeconds == null) return null
  const d = new Date(unixSeconds * 1000)
  const month = d.toLocaleDateString('en-GB', { month: 'long', year: 'numeric', timeZone: 'UTC' })
  const years = (Date.now() / 1000 - unixSeconds) / (365.25 * 86400)
  return years >= 1 ? `${month} (${Math.floor(years)} year${years >= 2 ? 's' : ''})` : month
}

// The most recently booted Pi. Reboots are automatic (kured, one node at a
// time after OS updates), so this is the last rolling-reboot step.
function lastReboot(nodes) {
  const up = nodes.filter((n) => n.reachable && n.uptimeSeconds != null)
  if (!up.length) return null
  const n = up.reduce((a, b) => (b.uptimeSeconds < a.uptimeSeconds ? b : a))
  return `${formatUptime(n.uptimeSeconds)} ago (${n.name.split(' - ')[0]})`
}

function FactList({ title, rows }) {
  return (
    <div style={{ flex: '1 1 260px', minWidth: 0 }}>
      <h3 style={{ margin: '0 0 10px', fontSize: '13px', fontWeight: 600, color: INK_PRIMARY, textTransform: 'uppercase', letterSpacing: '0.04em' }}>
        {title}
      </h3>
      <dl style={{ margin: 0, display: 'grid', gridTemplateColumns: 'minmax(84px, auto) 1fr', gap: '6px 12px', fontSize: '13px' }}>
        {rows
          .filter(([, v]) => v != null && v !== '')
          .flatMap(([k, v]) => [
            <dt key={`${k}-t`} style={{ color: INK_MUTED }}>
              {k}
            </dt>,
            <dd key={`${k}-d`} style={{ margin: 0, color: INK_SECONDARY }}>
              {v}
            </dd>,
          ])}
      </dl>
    </div>
  )
}

function ClusterFacts({ data }) {
  const c = data.cluster || {}
  const reachable = data.nodes.filter((n) => n.reachable)
  const sum = (key) => reachable.reduce((acc, n) => acc + (n[key] ?? 0), 0)
  const ready = data.nodes.filter((n) => n.ready).length
  const workers = data.nodes.filter((n) => !n.name.includes('control plane')).length

  const software = [
    ['Kubernetes', c.k3s ? `k3s ${c.k3s}, ${data.nodes.length - workers} control plane + ${workers} workers` : null],
    ['Datastore', 'SQLite (k3s default, via kine)'],
    ['OS', c.os ? `${c.os}, 64-bit` : null],
    ['Kernel', c.kernel],
    ['Runtime', c.runtime],
    ['Traffic', 'Kong (Gateway API), Tailscale to the VPS'],
    ['Monitoring', 'kube-prometheus-stack, blackbox exporter'],
    ['Patching', 'unattended-upgrades, kured reboots one Pi at a time'],
  ]
  const now = [
    ['Nodes', `${ready} of ${data.nodes.length} ready`],
    ['CPU cores', reachable.length ? `${sum('cpuCores')}` : null],
    ['Memory', reachable.length ? `${formatGiB(sum('memTotalBytes'))} GiB usable` : null],
    ['Pods', c.podsRunning != null ? `${c.podsRunning} running` : null],
    ['Workloads', c.workloads != null && c.namespaces != null ? `${c.workloads} in ${c.namespaces} namespaces` : null],
    ['Last reboot', lastReboot(data.nodes)],
    ['Running since', formatSince(c.createdAt)],
  ]

  return (
    <div style={{ marginBottom: '20px' }}>
      <Card>
        <div style={{ display: 'flex', flexWrap: 'wrap', gap: '24px 32px' }}>
          <FactList title="Hardware" rows={HARDWARE} />
          <FactList title="Software" rows={software} />
          <FactList title="Right now" rows={now} />
        </div>
      </Card>
    </div>
  )
}

// Real photo of the cluster (cropped, EXIF/GPS stripped, WebP). The
// thumbnail links to the larger version.
function ClusterPhoto() {
  return (
    <figure style={{ margin: 0, flex: '0 0 auto', width: '180px', maxWidth: '100%' }}>
      <a href="/photos/cluster.webp" target="_blank" rel="noreferrer">
        <img
          src="/photos/cluster-small.webp"
          alt="The four-Pi cluster on a shelf in the dark. Each Pi has two RGB LEDs: one for CPU load, magenta on the two busier Pis and blue on the quieter ones, and one for node state, green on all four"
          width="180"
          height="226"
          loading="lazy"
          style={{ display: 'block', width: '100%', height: 'auto', borderRadius: '10px', border: `1px solid ${BORDER}` }}
        />
      </a>
      <figcaption style={{ fontSize: '12px', color: INK_MUTED, marginTop: '6px' }}>
        The actual cluster. One LED per Pi follows its CPU load, the other its state in the cluster.
      </figcaption>
    </figure>
  )
}

function NodesSection({ apiBase }) {
  const [nodes, setNodes] = useState(null)
  const [error, setError] = useState('')

  useEffect(() => {
    const load = () => {
      fetch(`${apiBase}/api/nodes`)
        .then((r) => {
          if (!r.ok) throw new Error(`HTTP ${r.status}`)
          return r.json()
        })
        .then((d) => {
          setNodes(d)
          setError('')
        })
        .catch((err) => setError(err.message))
    }
    load()
    const interval = setInterval(load, 15_000)
    return () => clearInterval(interval)
  }, [apiBase])

  return (
    <section>
      <div style={{ display: 'flex', flexWrap: 'wrap', gap: '20px 32px', alignItems: 'flex-start', marginBottom: '20px' }}>
        <div style={{ flex: '1 1 320px', color: INK_SECONDARY, lineHeight: 1.6, maxWidth: '560px' }}>
          <p style={{ margin: 0 }}>
            The four Raspberry Pis that run this page and its checks, as a k3s Kubernetes cluster on a shelf at
            home. Live readings from the cluster's own Prometheus, refreshed every 15 seconds.
          </p>
          <p style={{ margin: '12px 0 0' }}>
            Each Pi has two RGB LEDs, and the two dots on its card show the same colours. The one by the name
            follows CPU load: blue when idle, turning red as it gets busy. The one on the right is what the cluster
            thinks of the Pi, from its node status and the alerts about it. When more than one applies, the first
            in this list wins:
          </p>
          <ul style={{ listStyle: 'none', margin: '8px 0 0', padding: 0, display: 'grid', gap: '6px' }}>
            {LED_STATE_LEGEND.map(([key, text]) => (
              <li key={key} style={{ display: 'flex', gap: '10px', alignItems: 'baseline' }}>
                <span style={{ position: 'relative', top: '1px' }}>
                  <LedDot size={10} color={STATE_LED[key].color} motion={STATE_LED[key].motion} />
                </span>
                <span>
                  <strong style={{ color: INK_PRIMARY, fontWeight: 600 }}>{STATE_LED[key].label}</strong> {text}
                </span>
              </li>
            ))}
          </ul>
        </div>
        <ClusterPhoto />
      </div>

      {error && !nodes && <div style={{ fontSize: '14px', color: INK_SECONDARY }}>Node stats unavailable: {error}</div>}
      {!nodes && !error && <div style={{ color: INK_SECONDARY }}>Loading…</div>}

      {nodes && (
        <>
          <ClusterFacts data={nodes} />
          <div
            style={{
              display: 'grid',
              gridTemplateColumns: 'repeat(auto-fit, minmax(240px, 1fr))',
              gap: '14px',
              marginBottom: '16px',
            }}
          >
            {nodes.nodes.map((n) => (
              <NodeCard key={n.name} n={n} />
            ))}
          </div>
          <div style={{ fontSize: '12px', color: INK_MUTED }}>
            Updated: {nodes.generatedAt}
            {error && ` · last refresh failed (${error})`}
          </div>
        </>
      )}
    </section>
  )
}

// Architecture diagram for the "How this page works" section. Plain SVG in a
// fixed coordinate system; on narrow screens its container scrolls sideways
// instead of shrinking the text below readable size.
const DIAGRAM_COLS = [10, 200, 390, 590]
const BOX_W = 160
const BOX_H = 46

function DiagramBox({ col, x: xAt, y, title, sub }) {
  const x = xAt ?? DIAGRAM_COLS[col]
  return (
    <g>
      <rect x={x} y={y} width={BOX_W} height={BOX_H} rx="8" fill={SURFACE} stroke={INK_MUTED} stroke-width="1" />
      <text x={x + BOX_W / 2} y={y + 19} text-anchor="middle" font-size="13" font-weight="600" fill={INK_PRIMARY}>
        {title}
      </text>
      <text x={x + BOX_W / 2} y={y + 35} text-anchor="middle" font-size="11" fill={INK_SECONDARY}>
        {sub}
      </text>
    </g>
  )
}

function DiagramArrow({ x1, y1, x2, y2, label, lx, ly, anchor = 'middle', marker = 'arrow' }) {
  return (
    <g>
      <line x1={x1} y1={y1} x2={x2} y2={y2} stroke={INK_SECONDARY} stroke-width="1.2" marker-end={`url(#${marker})`} />
      {label && (
        <text x={lx} y={ly} text-anchor={anchor} font-size="11" fill={INK_MUTED}>
          {label}
        </text>
      )}
    </g>
  )
}

function ArrowMarker({ id }) {
  return (
    <marker id={id} viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
      <path d="M0,0 L10,5 L0,10 z" fill={INK_SECONDARY} />
    </marker>
  )
}

// Box edges, for readable arrow coordinates.
const boxCx = (col) => DIAGRAM_COLS[col] + BOX_W / 2
const boxRight = (col) => DIAGRAM_COLS[col] + BOX_W
const boxLeft = (col) => DIAGRAM_COLS[col]

function ArchitectureDiagram() {
  const ROW = [20, 125, 215, 305, 390, 485]

  return (
    <div style={{ overflowX: 'auto' }}>
      <svg
        viewBox="0 0 760 545"
        role="img"
        aria-label="Architecture: browser to Cloudflare to nginx on a VPS, over Tailscale to a Kong gateway on each of the four Pis, which routes to status-web and status-api. A CronJob checks the public services and writes the results into a ConfigMap mounted by status-api. Prometheus scrapes the API's metrics and the node exporters, answers the API's queries for the node readings, and sends alerts to two Alertmanagers, which notify a phone and send a constant heartbeat to RunGuard outside the cluster."
        style={{ width: '100%', minWidth: '640px', display: 'block' }}
      >
        <defs>
          <ArrowMarker id="arrow" />
        </defs>

        {/* Cluster boundary */}
        <rect x="185" y="95" width="570" height="350" rx="12" fill="none" stroke={INK_MUTED} stroke-dasharray="5 4" />
        <text x="200" y="114" font-size="11" fill={INK_MUTED}>
          k3s cluster · 4 × Raspberry Pi
        </text>

        <DiagramBox col={0} y={ROW[0]} title="Browser" sub="you" />
        <DiagramBox col={1} y={ROW[0]} title="Cloudflare" sub="DNS, TLS, cache" />
        <DiagramBox col={2} y={ROW[0]} title="nginx" sub="on a small VPS" />
        <DiagramArrow x1={boxRight(0)} y1={ROW[0] + 23} x2={boxLeft(1)} y2={ROW[0] + 23} />
        <DiagramArrow x1={boxRight(1)} y1={ROW[0] + 23} x2={boxLeft(2)} y2={ROW[0] + 23} />

        <DiagramBox col={2} y={ROW[1]} title="Kong" sub="Gateway API · one per Pi" />
        <DiagramArrow x1={boxCx(2)} y1={ROW[0] + BOX_H} x2={boxCx(2)} y2={ROW[1]} label="Tailscale · all 4 Pis" lx={boxCx(2) + 8} ly={ROW[0] + 72} anchor="start" />

        <DiagramBox col={1} y={ROW[2]} title="status-web" sub="Preact · status.smega.eu" />
        <DiagramBox col={3} y={ROW[2]} title="status-api" sub="Go · api-status.smega.eu" />
        <DiagramArrow x1={boxLeft(2) + 20} y1={ROW[1] + BOX_H} x2={boxCx(1) + 30} y2={ROW[2]} />
        <DiagramArrow x1={boxRight(2) - 20} y1={ROW[1] + BOX_H} x2={boxCx(3) - 30} y2={ROW[2]} />

        <DiagramBox col={0} y={ROW[3]} title="Public services" sub="checked every 5 min" />
        <DiagramBox col={1} y={ROW[3]} title="status-checker" sub="CronJob, Python" />
        <DiagramBox col={2} y={ROW[3]} title="ConfigMap" sub="24 hours + 30 days" />
        <DiagramBox col={3} y={ROW[3]} title="Prometheus" sub="kube-prometheus-stack" />
        <DiagramArrow x1={boxLeft(1)} y1={ROW[3] + 23} x2={boxRight(0)} y2={ROW[3] + 23} />
        <DiagramArrow x1={boxRight(1)} y1={ROW[3] + 23} x2={boxLeft(2)} y2={ROW[3] + 23} />
        <DiagramArrow x1={boxRight(2) - 20} y1={ROW[3]} x2={boxLeft(3) + 15} y2={ROW[2] + BOX_H} label="mounted" lx={boxRight(2) - 2} ly={ROW[3] - 22} anchor="middle" />
        <DiagramArrow x1={boxCx(3) - 30} y1={ROW[2] + BOX_H} x2={boxCx(3) - 30} y2={ROW[3]} label="metrics" lx={boxCx(3) - 36} ly={ROW[3] - 18} anchor="end" />
        <DiagramArrow x1={boxCx(3) + 30} y1={ROW[3]} x2={boxCx(3) + 30} y2={ROW[2] + BOX_H} label="PromQL" lx={boxCx(3) + 36} ly={ROW[3] - 18} anchor="start" />

        <DiagramBox col={1} y={ROW[4]} title="pi-temp-led" sub="2 LEDs: load + state" />
        <DiagramBox col={2} y={ROW[4]} title="Alertmanager" sub="× 2, on different Pis" />
        <DiagramBox col={3} y={ROW[4]} title="node-exporter" sub="+ kube-state-metrics" />
        <DiagramArrow x1={boxCx(3)} y1={ROW[4]} x2={boxCx(3)} y2={ROW[3] + BOX_H} label="scrape" lx={boxCx(3) + 8} ly={ROW[4] - 18} anchor="start" />
        <DiagramArrow x1={boxLeft(3) + 15} y1={ROW[3] + BOX_H} x2={boxRight(2) - 15} y2={ROW[4]} label="alerts" lx={boxLeft(3) + 22} ly={ROW[4] - 14} anchor="start" />

        {/* Outside the cluster: where alerts end up */}
        <DiagramBox col={1} y={ROW[5]} title="My phone" sub="ntfy push" />
        <DiagramBox col={2} y={ROW[5]} title="RunGuard" sub="on the VPS, outside k3s" />
        <DiagramArrow x1={boxLeft(2) + 20} y1={ROW[4] + BOX_H} x2={boxCx(1) + 30} y2={ROW[5]} label="alerts" lx={boxLeft(2) - 44} ly={ROW[4] + 66} anchor="end" />
        <DiagramArrow x1={boxCx(2) + 20} y1={ROW[4] + BOX_H} x2={boxCx(2) + 20} y2={ROW[5]} label="heartbeat" lx={boxCx(2) + 28} ly={ROW[4] + 70} anchor="start" />
      </svg>
    </div>
  )
}

// How a new version of this page reaches visitors: CI, the registry, Flux
// and Flagger. Same boxes as the architecture diagram, three columns.
function DeployDiagram() {
  // Wider gaps than the architecture diagram, so the arrow labels fit.
  const COL = [10, 230, 450]
  const ROW = [10, 130]
  const dCx = (c) => COL[c] + BOX_W / 2
  const dRight = (c) => COL[c] + BOX_W
  const dLeft = (c) => COL[c]
  const A = (props) => <DiagramArrow marker="arrow-deploy" {...props} />

  return (
    <div style={{ overflowX: 'auto', margin: '4px 0 16px' }}>
      <svg
        viewBox="0 0 620 190"
        role="img"
        aria-label="Deployment: a push to the GitHub repo starts GitHub Actions, which builds the arm64 image, scans it and pushes it signed to a private registry. Flux sees the new tag, writes it into the repo and applies the repo to the cluster. Flagger starts the new version as a canary and moves traffic to it in steps; the cluster only runs images whose signature it can verify."
        style={{ width: '100%', minWidth: '520px', maxWidth: '680px', display: 'block' }}
      >
        <defs>
          <ArrowMarker id="arrow-deploy" />
        </defs>

        <DiagramBox x={COL[0]} y={ROW[0]} title="GitHub repo" sub="code + manifests" />
        <DiagramBox x={COL[1]} y={ROW[0]} title="GitHub Actions" sub="arm64 build, Trivy scan" />
        <DiagramBox x={COL[2]} y={ROW[0]} title="Private registry" sub="signed image + SBOM" />
        <A x1={dRight(0)} y1={ROW[0] + 23} x2={dLeft(1)} y2={ROW[0] + 23} label="push" lx={(dRight(0) + dLeft(1)) / 2} ly={ROW[0] + 15} />
        <A x1={dRight(1)} y1={ROW[0] + 23} x2={dLeft(2)} y2={ROW[0] + 23} />

        <DiagramBox x={COL[0]} y={ROW[1]} title="Flux" sub="applies the repo" />
        <DiagramBox x={COL[1]} y={ROW[1]} title="Flagger" sub="canary, 10% → 50%" />
        <DiagramBox x={COL[2]} y={ROW[1]} title="status-web" sub="signature checked" />
        <A x1={dCx(0)} y1={ROW[0] + BOX_H} x2={dCx(0)} y2={ROW[1]} label="git" lx={dCx(0) + 8} ly={ROW[0] + 90} anchor="start" />
        <A x1={dLeft(2) + 20} y1={ROW[0] + BOX_H} x2={dRight(0) - 10} y2={ROW[1]} label="new tag, written to git" lx={dCx(1) - 25} ly={ROW[0] + 66} />
        <A x1={dRight(0)} y1={ROW[1] + 23} x2={dLeft(1)} y2={ROW[1] + 23} />
        <A x1={dRight(1)} y1={ROW[1] + 23} x2={dLeft(2)} y2={ROW[1] + 23} label="promote" lx={(dRight(1) + dLeft(2)) / 2} ly={ROW[1] + 15} />
      </svg>
    </div>
  )
}

function formatIncidentDate(iso) {
  return new Date(`${iso}T00:00:00Z`).toLocaleDateString('en-GB', { day: 'numeric', month: 'short', year: 'numeric', timeZone: 'UTC' })
}

function IncidentEntry({ i }) {
  const label = { fontWeight: 600, color: INK_PRIMARY }
  const p = { margin: '6px 0 0', fontSize: '14px', color: INK_SECONDARY, lineHeight: 1.6 }
  const outage = i.impact === 'outage'
  return (
    <article style={{ padding: '18px 0', borderTop: `1px solid ${BORDER}` }}>
      <div style={{ display: 'flex', alignItems: 'baseline', gap: '10px', flexWrap: 'wrap' }}>
        <time dateTime={i.date} style={{ fontSize: '12px', color: INK_MUTED, minWidth: '88px' }}>
          {formatIncidentDate(i.date)}
        </time>
        <h3 style={{ margin: 0, fontSize: '15px', fontWeight: 600, color: INK_PRIMARY }}>{i.title}</h3>
        <span
          style={{
            fontSize: '11px',
            padding: '2px 8px',
            borderRadius: '999px',
            border: `1px solid ${outage ? `${CRITICAL}55` : BORDER}`,
            color: outage ? CRITICAL : INK_SECONDARY,
          }}
        >
          {outage ? `Outage · ${i.duration}` : `No outage · ${i.duration}`}
        </span>
      </div>
      <div style={{ maxWidth: '760px' }}>
        <p style={p}>{i.what}</p>
        <p style={p}>
          <span style={label}>Fix:</span> {i.fix}
        </p>
        <p style={p}>
          <span style={label}>Since then:</span> {i.lesson}
        </p>
        {i.link && (
          <p style={p}>
            <a href={i.link} target="_blank" rel="noreferrer" style={{ color: INK_PRIMARY, fontWeight: 500 }}>
              Full write-up
            </a>
          </p>
        )}
      </div>
    </article>
  )
}

// Loaded only when the tab is opened: the log only grows, and the
// Services view shouldn't download every write-up to show the status.
// Not part of the bundle: content/incidents.json in the repo, mounted from
// a ConfigMap, so a new entry needs no image build.
function IncidentsView() {
  const [incidents, setIncidents] = useState(null)
  const [error, setError] = useState(false)
  useEffect(() => {
    fetch('/content/incidents.json', { cache: 'no-cache' })
      .then((r) => (r.ok ? r.json() : Promise.reject(new Error(r.status))))
      .then(setIncidents, () => setError(true))
  }, [])
  return (
    <>
      <PageIntro title="Incident log">
        What broke, what fixed it and what changed afterwards, including the problems nobody outside noticed.
      </PageIntro>
      {error && <p style={{ color: CRITICAL, fontSize: '14px' }}>Could not load the incident log.</p>}
      {!incidents && !error && <p style={{ color: INK_MUTED, fontSize: '14px' }}>Loading...</p>}
      {incidents && incidents.map((i) => <IncidentEntry key={`${i.date}-${i.title}`} i={i} />)}
    </>
  )
}

const GAME_DAY_RESULT = {
  pass: { text: 'Pass', color: GOOD },
  fail: { text: 'Fail', color: CRITICAL },
  'fail-then-pass': { text: 'Failed, fixed, passed', color: GOOD },
  finding: { text: 'Finding', color: null },
}

function GameDayEntry({ g }) {
  const label = { fontWeight: 600, color: INK_PRIMARY }
  const p = { margin: '6px 0 0', fontSize: '14px', color: INK_SECONDARY, lineHeight: 1.6 }
  const r = GAME_DAY_RESULT[g.result] || { text: g.result, color: null }
  return (
    <article style={{ padding: '18px 0', borderTop: `1px solid ${BORDER}` }}>
      <div style={{ display: 'flex', alignItems: 'baseline', gap: '10px', flexWrap: 'wrap' }}>
        <time dateTime={g.date} style={{ fontSize: '12px', color: INK_MUTED, minWidth: '88px' }}>
          {formatIncidentDate(g.date)}
        </time>
        <h3 style={{ margin: 0, fontSize: '15px', fontWeight: 600, color: INK_PRIMARY }}>{g.title}</h3>
        <span
          style={{
            fontSize: '11px',
            padding: '2px 8px',
            borderRadius: '999px',
            border: `1px solid ${r.color ? `${r.color}55` : BORDER}`,
            color: r.color || INK_SECONDARY,
          }}
        >
          {r.text}
          {g.runs > 1 ? ` · ${g.runs} runs` : ''}
        </span>
      </div>
      <div style={{ maxWidth: '760px' }}>
        <p style={p}>{g.measured}</p>
        {g.found && (
          <p style={p}>
            <span style={label}>Found:</span> {g.found}
          </p>
        )}
        {g.fix && (
          <p style={p}>
            <span style={label}>Changed:</span> {g.fix}
          </p>
        )}
        {g.link && (
          <p style={p}>
            <a href={g.link} target="_blank" rel="noreferrer" style={{ color: INK_PRIMARY, fontWeight: 500 }}>
              Full write-up
            </a>
          </p>
        )}
      </div>
    </article>
  )
}

// Breaking the cluster on purpose, and what each time found. Like the
// incident log: content/game-days.json, mounted from a ConfigMap.
function GameDaysView() {
  const [days, setDays] = useState(null)
  const [error, setError] = useState(false)
  useEffect(() => {
    fetch('/content/game-days.json', { cache: 'no-cache' })
      .then((r) => (r.ok ? r.json() : Promise.reject(new Error(r.status))))
      .then(setDays, () => setError(true))
  }, [])
  const runs = days ? days.reduce((n, g) => n + (g.runs || 1), 0) : 0
  const changed = days ? days.filter((g) => g.fix).length : 0
  return (
    <>
      <PageIntro title="Game days">
        I break the cluster on purpose, with a script that measures what visitors would have seen, and write down
        what each run found. A failed run is the useful kind: it finds the next thing to fix before a real failure
        does. One of them runs by itself on the first Tuesday of every month.
      </PageIntro>
      {days && (
        <Card>
          <div style={{ display: 'flex', flexWrap: 'wrap', gap: '20px 32px' }}>
            <StatTile label="Scenarios" value={days.length} detail="node and DNS crashes, a dead control plane, broken releases" />
            <StatTile label="Runs" value={runs} detail="most with the sites probed from outside every second" />
            <StatTile label="Led to a change" value={changed} detail="in the cluster, the alerts or the scripts" />
          </div>
        </Card>
      )}
      {error && <p style={{ color: CRITICAL, fontSize: '14px' }}>Could not load the game days.</p>}
      {!days && !error && <p style={{ color: INK_MUTED, fontSize: '14px' }}>Loading...</p>}
      <div style={{ marginTop: '12px' }}>{days && days.map((g) => <GameDayEntry key={`${g.date}-${g.scenario}-${g.title}`} g={g} />)}</div>
    </>
  )
}

function formatAgo(iso) {
  const s = Math.max(0, (Date.now() - new Date(iso).getTime()) / 1000)
  if (s < 90) return 'just now'
  if (s < 5400) return `${Math.round(s / 60)} min ago`
  if (s < 129600) return `${Math.round(s / 3600)} h ago`
  return `${Math.round(s / 86400)} days ago`
}

// The watchers outside the cluster, as reported to RunGuard (see
// cron/check_status.py). A run that is overdue counts as a problem too.
function Watcher({ w, label, ok, failed }) {
  if (!w || !w.lastAt) return null
  const good = w.onTime && w.lastStatus === 'ok'
  return (
    <span>
      {label}:{' '}
      <span style={{ color: good ? GOOD : CRITICAL, fontWeight: 500 }}>
        {good ? ok : w.lastStatus === 'ok' ? 'overdue' : failed}
      </span>
      , {formatAgo(w.lastAt)}
    </span>
  )
}

function WatchersLine({ watchers }) {
  if (!watchers || (!watchers.externalProbe && !watchers.restoreTest)) return null
  return (
    <div style={{ fontSize: '12px', color: INK_MUTED, display: 'flex', flexWrap: 'wrap', gap: '4px 14px', marginTop: '6px' }}>
      <Watcher w={watchers.externalProbe} label="Outside-in check from the VPS" ok="passing" failed="failing" />
      <Watcher w={watchers.restoreTest} label="Backup restore test" ok="passed" failed="failed" />
    </div>
  )
}

// Badge slugs must match backend/badge.go's slugify().
function slugify(name) {
  return name
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
}

function BadgesSection({ apiBase, services }) {
  const [copied, setCopied] = useState('')
  const copy = (slug, text) => {
    navigator.clipboard?.writeText(text).then(() => {
      setCopied(slug)
      setTimeout(() => setCopied(''), 1500)
    })
  }
  return (
    <details style={{ marginBottom: '24px' }}>
      <summary style={{ cursor: 'pointer', fontSize: '13px', color: INK_SECONDARY }}>Uptime badges for READMEs</summary>
      <div style={{ marginTop: '12px', display: 'grid', gap: '10px' }}>
        {services.map((s) => {
          const slug = slugify(s.name)
          const md = `[![uptime](${apiBase}/badge/${slug}.svg)](https://status.smega.eu)`
          return (
            <div key={slug} style={{ display: 'flex', alignItems: 'center', gap: '12px', flexWrap: 'wrap', fontSize: '12px' }}>
              <span style={{ width: '140px', color: INK_PRIMARY }}>{s.name}</span>
              <span style={{ width: '110px' }}>
                <img src={`${apiBase}/badge/${slug}.svg`} alt={`${s.name} uptime`} height="20" style={{ display: 'block' }} />
              </span>
              <code
                style={{
                  flex: '1 1 320px',
                  minWidth: 0,
                  overflowX: 'auto',
                  whiteSpace: 'nowrap',
                  padding: '4px 8px',
                  borderRadius: '6px',
                  background: SURFACE,
                  border: `1px solid ${BORDER}`,
                  color: INK_SECONDARY,
                }}
              >
                {md}
              </code>
              <button
                type="button"
                onClick={() => copy(slug, md)}
                style={{
                  border: `1px solid ${BORDER}`,
                  borderRadius: '6px',
                  background: SURFACE,
                  padding: '4px 10px',
                  fontSize: '12px',
                  cursor: 'pointer',
                  color: INK_SECONDARY,
                }}
              >
                {copied === slug ? 'Copied' : 'Copy'}
              </button>
            </div>
          )
        })}
      </div>
    </details>
  )
}

// Baked in at image build time by CI, build-image.yml (Docker build
// args -> VITE_* env), so the page can say which commit it is running.
const BUILD = {
  sha: import.meta.env.VITE_BUILD_SHA,
  time: import.meta.env.VITE_BUILD_TIME,
  message: import.meta.env.VITE_BUILD_MESSAGE,
}

function formatBuildTime(iso) {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return d.toLocaleString('en-GB', {
    day: 'numeric',
    month: 'short',
    year: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
    timeZone: 'UTC',
    timeZoneName: 'short',
  })
}

function LastDeploy() {
  if (!BUILD.sha || !BUILD.time) return null
  return (
    <div style={{ marginTop: '16px', paddingTop: '12px', borderTop: `1px solid ${BORDER}`, fontSize: '12px', color: INK_MUTED }}>
      Last deploy: {formatBuildTime(BUILD.time)} · <code>{BUILD.sha}</code>
      {BUILD.message && <> · {BUILD.message}</>}
    </div>
  )
}

// The last canary release (Flagger), from status-api's /api/release.
function LastRelease({ apiBase }) {
  const [rel, setRel] = useState(null)

  useEffect(() => {
    const load = () => {
      fetch(`${apiBase}/api/release`)
        .then((r) => (r.ok ? r.json() : null))
        .then((d) => setRel(d))
        .catch(() => setRel(null))
    }
    load()
    const interval = setInterval(load, 60_000)
    return () => clearInterval(interval)
  }, [apiBase])

  if (!rel || !rel.outcome) return null
  const when = (t) => formatBuildTime(new Date(t * 1000).toISOString())
  const mins = rel.durationSeconds != null ? Math.max(1, Math.round(rel.durationSeconds / 60)) : null
  let text
  if (rel.outcome === 'in progress') {
    text = `Release in progress: the new version is a canary at ${rel.canaryWeight ?? 0}% of the traffic.`
  } else if (rel.outcome === 'rolled back') {
    text = `Last release attempt: failed its canary checks and was rolled back on ${when(rel.finishedAt)} after ${mins} min. The version above kept serving.`
  } else {
    text = `Last release: rolled out as a canary, promoted on ${when(rel.finishedAt)} after ${mins} min.`
  }
  const week =
    rel.releases > 1
      ? ` ${rel.releases} releases in the last ${rel.windowDays} days, ${rel.rolledBack} rolled back.`
      : ''
  return (
    <div style={{ marginTop: '6px', fontSize: '12px', color: INK_MUTED }}>
      {text}
      {week}
    </div>
  )
}

// The error budget policy, from status-api's /api/freeze: while a cluster
// service has spent its 30-day error budget, new versions stop going out.
function DeployFreeze({ apiBase }) {
  const [f, setF] = useState(null)

  useEffect(() => {
    const load = () => {
      fetch(`${apiBase}/api/freeze`)
        .then((r) => (r.ok ? r.json() : null))
        .then((d) => setF(d))
        .catch(() => setF(null))
    }
    load()
    const interval = setInterval(load, 60_000)
    return () => clearInterval(interval)
  }, [apiBase])

  if (!f) return null
  const left = f.budgets
    .map((b) => `${b.service} ${Math.max(0, Math.round(b.remaining * 100))}%`)
    .join(', ')
  const policy = (
    <a
      href="https://github.com/smega/raspberry-k3s/blob/main/runbooks/DeployFreeze.md"
      target="_blank"
      rel="noreferrer"
      style={{ color: 'inherit' }}
    >
      error budget policy
    </a>
  )
  if (f.frozen) {
    const since = f.since != null ? ` since ${formatBuildTime(new Date(f.since * 1000).toISOString())}` : ''
    return (
      <div style={{ marginTop: '6px', fontSize: '12px', color: INK_SECONDARY }}>
        <span style={{ color: CRITICAL, fontWeight: 600 }}>New versions are frozen{since}.</span>{' '}
        {f.services.join(' and ')} spent {f.services.length > 1 ? 'their' : 'its'} 30-day error budget, so the{' '}
        {policy} holds new builds back until it recovers. A hotfix can still go out by hand.
      </div>
    )
  }
  return (
    <div style={{ marginTop: '6px', fontSize: '12px', color: INK_MUTED }}>
      New versions go out by themselves while the cluster's services have error budget left, by the {policy}.
      {left && <> Left now: {left}.</>}
    </div>
  )
}

function formatDuration(seconds) {
  if (seconds < 90) return `${Math.round(seconds)} s`
  if (seconds < 90 * 60) return `${Math.round(seconds / 60)} min`
  if (seconds < 48 * 3600) return `${(seconds / 3600).toFixed(1)} h`
  return `${Math.round(seconds / 86400)} days`
}

function StatTile({ label, value, detail }) {
  return (
    <div style={{ flex: '1 1 150px', minWidth: 0 }}>
      <div style={{ fontSize: '12px', color: INK_MUTED, marginBottom: '4px' }}>{label}</div>
      <div style={{ fontSize: '26px', fontWeight: 600, color: INK_PRIMARY, lineHeight: 1.2 }}>{value}</div>
      <div style={{ fontSize: '12px', color: INK_SECONDARY, marginTop: '4px' }}>{detail}</div>
    </div>
  )
}

// The four DORA metrics for this page, from status-api's /api/dora:
// measured from the cluster and GitHub, nothing typed in by hand.
function DeliverySection({ apiBase }) {
  const [d, setD] = useState(null)

  useEffect(() => {
    const load = () => {
      fetch(`${apiBase}/api/dora`)
        .then((r) => (r.ok ? r.json() : null))
        .then((v) => setD(v))
        .catch(() => setD(null))
    }
    load()
    const interval = setInterval(load, 10 * 60_000)
    return () => clearInterval(interval)
  }, [apiBase])

  if (!d || !d.deploys) return null
  const windowStart = Date.now() / 1000 - d.windowDays * 86400
  const span =
    d.since != null && d.since > windowStart + 86400
      ? `since ${new Date(d.since * 1000).toLocaleDateString('en-GB', { day: 'numeric', month: 'short', timeZone: 'UTC' })}`
      : `in the last ${d.windowDays} days`
  const changes = d.deploys + d.failed
  const p = { margin: '16px 0 0', fontSize: '13px', color: INK_SECONDARY, lineHeight: 1.6, maxWidth: '720px' }
  return (
    <section style={{ marginTop: '48px' }}>
      <h2 style={{ fontSize: '20px', fontWeight: 600, margin: '0 0 16px', color: INK_PRIMARY }}>How often it ships</h2>
      <Card>
        <div style={{ display: 'flex', flexWrap: 'wrap', gap: '20px 32px' }}>
          <StatTile label="Deploys" value={d.deploys} detail={span} />
          <StatTile
            label="Lead time"
            value={d.leadTimeSeconds != null ? formatDuration(d.leadTimeSeconds) : '-'}
            detail="median, commit to live"
          />
          <StatTile
            label="Change failure rate"
            value={d.changeFailureRate != null ? `${Math.round(d.changeFailureRate * 100)}%` : '-'}
            detail={`${d.failed} of ${changes} changes rolled back`}
          />
          <StatTile
            label="Time to restore"
            value={d.restoreSeconds != null ? formatDuration(d.restoreSeconds) : '-'}
            detail={d.failed ? 'median, failed release to rollback' : 'no failed release'}
          />
        </div>
        <p style={p}>
          The four DORA metrics for this page, measured, not typed in: a deploy is a build that reached the live
          version (Flagger's primary), lead time runs from the commit on GitHub to that moment, and a failure is a
          canary Flagger rolled back. Platform changes such as Kong or k3s upgrades are not deploys of this page; when
          they went wrong, they are in the incident list.
        </p>
      </Card>
    </section>
  )
}

// What visitors actually got, from Kong's per-request metrics, through
// status-api's /api/traffic: the numbers the traffic SLOs alert on.
// How out of date the cluster is: every update not running yet and how long
// it has waited, from status-api's /api/drift ( alert-diagnostics checks
// Renovate's open pull requests and k3s's stable channel every 6 hours ).
function DriftSection({ apiBase }) {
  const [d, setD] = useState(null)
  useEffect(() => {
    fetch(`${apiBase}/api/drift`)
      .then((r) => (r.ok ? r.json() : null))
      .then(setD)
      .catch(() => setD(null))
  }, [apiBase])
  if (!d || d.checkedAt == null) return null
  const days = (v) => (v < 1 ? 'today' : `${Math.round(v)} ${Math.round(v) === 1 ? 'day' : 'days'}`)
  const oldest = d.waiting.length ? d.waiting[0].days : 0
  const row = { display: 'flex', justifyContent: 'space-between', gap: '12px', fontSize: '13px', padding: '4px 0', borderBottom: `1px solid ${BORDER}` }
  return (
    <section style={{ marginTop: '48px' }}>
      <h2 style={{ fontSize: '20px', fontWeight: 600, margin: '0 0 16px', color: INK_PRIMARY }}>How out of date</h2>
      <Card>
        <div style={{ display: 'flex', flexWrap: 'wrap', gap: '20px 32px' }}>
          <StatTile label="Updates waiting" value={d.waiting.length} detail="newer versions not running here yet" />
          <StatTile label="Oldest" value={d.waiting.length ? days(oldest) : '-'} detail="alert after 30 days" />
          <StatTile
            label="Merged updates waited"
            value={d.leadTimeDays != null ? days(d.leadTimeDays) : '-'}
            detail={d.leadTimeMerged != null ? `median of ${d.leadTimeMerged}, last 30 days` : 'last 30 days'}
          />
        </div>
        {d.waiting.length > 0 && (
          <div style={{ marginTop: '20px', maxWidth: '520px' }}>
            {d.waiting.map((u) => (
              <div key={`${u.component}-${u.latest}`} style={row}>
                <span style={{ color: INK_PRIMARY, overflow: 'hidden', textOverflow: 'ellipsis' }}>
                  {u.component} {u.current ? `${u.current} → ` : ''}
                  {u.latest}
                </span>
                <span style={{ color: INK_SECONDARY, whiteSpace: 'nowrap' }}>{days(u.days)}</span>
              </div>
            ))}
          </div>
        )}
        <p style={{ margin: '16px 0 0', fontSize: '13px', color: INK_SECONDARY, lineHeight: 1.6, maxWidth: '720px' }}>
          Renovate opens a pull request for every newer chart, image, library and CI action, and merges the minor and
          patch ones itself once the checks pass. What waits here is mostly a major version for me to read first, or a
          k3s release behind its stable channel. Checked every 6 hours.
        </p>
      </Card>
    </section>
  )
}

// What a failure would cost, measured: the age of the last good backup ( RPO )
// and the restore times ( RTO ), from status-api's /api/recovery.
function RecoverySection({ apiBase }) {
  const [r, setR] = useState(null)
  useEffect(() => {
    fetch(`${apiBase}/api/recovery`)
      .then((x) => (x.ok ? x.json() : null))
      .then(setR)
      .catch(() => setR(null))
  }, [apiBase])
  if (!r || r.backupLastAt == null) return null
  const ago = (s) => (s < 5400 ? `${Math.round(s / 60)} min` : `${(s / 3600).toFixed(1)} h`)
  const age = Date.now() / 1000 - r.backupLastAt
  return (
    <section style={{ marginTop: '48px' }}>
      <h2 style={{ fontSize: '20px', fontWeight: 600, margin: '0 0 16px', color: INK_PRIMARY }}>If it all broke now</h2>
      <Card>
        <div style={{ display: 'flex', flexWrap: 'wrap', gap: '20px 32px' }}>
          <StatTile
            label="Cluster state lost ( RPO )"
            value={ago(age)}
            detail={`since the last backup; one every ${r.backupEveryHours} hours, at most that`}
          />
          <StatTile
            label="Datastore back ( restore test )"
            value={r.restoreTestSeconds != null ? `${Math.round(r.restoreTestSeconds)} s` : '-'}
            detail={
              r.restoreTestAt
                ? `${r.restoreTestOk ? 'passed' : 'FAILED'} ${formatAgo(r.restoreTestAt)}, every week`
                : 'every week'
            }
          />
          <StatTile
            label="Whole cluster from git ( RTO )"
            value={`${(r.rebuildFromGitSeconds / 60).toFixed(1)} min`}
            detail={`every app running, timed on ${formatIncidentDate(r.rebuildMeasuredOn)}`}
          />
        </div>
        <p style={{ margin: '16px 0 0', fontSize: '13px', color: INK_SECONDARY, lineHeight: 1.6, maxWidth: '720px' }}>
          Everything that describes the cluster is in git and applied by Flux, secrets included ( encrypted ), so
          that part is lost only with GitHub. What git doesn't hold is the Kubernetes datastore: it is backed up to the
          VPS every 6 hours, and every week the newest backup is started as a throwaway server and checked against what
          it should contain. Metrics and logs aren't backed up: losing their history costs graphs, not the service.
        </p>
      </Card>
    </section>
  )
}

function TrafficSection({ apiBase }) {
  const [t, setT] = useState(null)

  useEffect(() => {
    const load = () => {
      fetch(`${apiBase}/api/traffic`)
        .then((r) => (r.ok ? r.json() : null))
        .then((v) => setT(v))
        .catch(() => setT(null))
    }
    load()
    const interval = setInterval(load, 5 * 60_000)
    return () => clearInterval(interval)
  }, [apiBase])

  if (!t || t.requests == null) return null
  const windowStart = Date.now() / 1000 - t.windowHours * 3600
  const span =
    t.since != null && t.since > windowStart + 3600
      ? `since ${formatBuildTime(new Date(t.since * 1000).toISOString())}`
      : `in the last ${t.windowHours} hours`
  const pct = (v, digits) => (v == null ? '-' : `${(v * 100).toFixed(digits)}%`)
  const p = { margin: '16px 0 0', fontSize: '13px', color: INK_SECONDARY, lineHeight: 1.6, maxWidth: '720px' }
  return (
    <section style={{ marginTop: '48px' }}>
      <h2 style={{ fontSize: '20px', fontWeight: 600, margin: '0 0 16px', color: INK_PRIMARY }}>What visitors got</h2>
      <Card>
        <div style={{ display: 'flex', flexWrap: 'wrap', gap: '20px 32px' }}>
          <StatTile label="Requests" value={Math.round(t.requests).toLocaleString('en-GB')} detail={span} />
          <StatTile label="Server errors" value={pct(t.errorRatio, 2)} detail="5xx answers, SLO under 0.5%" />
          <StatTile
            label="Page latency"
            value={t.pageP95Ms != null ? `${Math.round(t.pageP95Ms)} ms` : '-'}
            detail="95th percentile, this page"
          />
          <StatTile label="Under 250 ms" value={pct(t.pageFastRatio, 1)} detail="this page, SLO 99%" />
        </div>
        <p style={p}>
          Counted at the gateway for every request, not sampled: the uptime on the Services tab comes from one check
          every 5 minutes, these from everything visitors actually asked for. Both have their own error budget and
          alerts.
        </p>
        {t.rumViews > 0 && (
          <>
            <div style={{ display: 'flex', flexWrap: 'wrap', gap: '20px 32px', marginTop: '24px' }}>
              <StatTile
                label="Page shown ( LCP )"
                value={t.rumLcpP75 != null ? `${t.rumLcpP75.toFixed(1)} s` : '-'}
                detail={`75th percentile, ${pct(t.rumLcpGood, 0)} within 2.5 s`}
              />
              <StatTile
                label="Response to a click ( INP )"
                value={t.rumInpP75 != null ? `${Math.round(t.rumInpP75 * 1000)} ms` : '-'}
                detail={`75th percentile, ${pct(t.rumInpGood, 0)} within 200 ms`}
              />
              <StatTile
                label="Page views measured"
                value={Math.round(t.rumViews).toLocaleString('en-GB')}
                detail="in the last 7 days"
              />
            </div>
            <p style={p}>
              These come from your browser, not the server: this page measures how it loads for you ( the Web Vitals )
              and sends the numbers when you leave. No cookie, no id, nothing about you. SLO: 90% of page views within
              Google's "good" for both.
            </p>
          </>
        )}
      </Card>
    </section>
  )
}

// What the whole cluster draws from the wall: a metering smart plug in front
// of the USB hub that feeds all four Pis, through status-api's /api/power.
// A taller Sparkline with a hover readout, for the Power section: the
// pointer ( or the arrow keys ) picks the nearest point and the header shows
// its value and time instead of the range.
function PowerChart({ label, points, unit, digits, withDate }) {
  const [hover, setHover] = useState(null)
  const fmt = (v) => `${v.toFixed(digits)}${unit}`
  const when = (t) =>
    new Date(t * 1000).toLocaleString('en-GB', {
      ...(withDate ? { day: 'numeric', month: 'short' } : {}),
      hour: '2-digit',
      minute: '2-digit',
    })
  const header = (right) => (
    <div style={{ display: 'flex', justifyContent: 'space-between', gap: '8px', fontSize: '11px', color: INK_MUTED, marginBottom: '2px' }}>
      <span>{label}</span>
      <span>{right}</span>
    </div>
  )
  if (!points || points.length < 2) {
    return <div style={{ marginTop: '12px' }}>{header('no history yet')}</div>
  }
  const W = 240
  const H = 44
  const vals = points.map((p) => p.v)
  const lo = Math.min(...vals)
  const hi = Math.max(...vals)
  const span = hi - lo || 1
  const x = (i) => (i / (points.length - 1)) * W
  const y = (v) => H - 3 - ((v - lo) / span) * (H - 6)
  const d = points.map((p, i) => `${i === 0 ? 'M' : 'L'}${x(i).toFixed(1)},${y(p.v).toFixed(1)}`).join(' ')
  const pick = (e) => {
    const box = e.currentTarget.getBoundingClientRect()
    const f = Math.min(1, Math.max(0, (e.clientX - box.left) / box.width))
    setHover(Math.round(f * (points.length - 1)))
  }
  const key = (e) => {
    const last = points.length - 1
    const step = { ArrowLeft: -1, ArrowRight: 1 }[e.key]
    if (step == null) return
    e.preventDefault()
    setHover((i) => Math.min(last, Math.max(0, (i ?? last) + step)))
  }
  const hp = hover != null ? points[hover] : null
  return (
    <div style={{ marginTop: '12px' }}>
      {header(hp ? `${fmt(hp.v)} · ${when(hp.t)}` : `${fmt(lo)} to ${fmt(hi)}`)}
      <div
        tabIndex={0}
        role="img"
        aria-label={`${label}: ${fmt(lo)} to ${fmt(hi)}, now ${fmt(vals[vals.length - 1])}`}
        onPointerMove={pick}
        onPointerDown={pick}
        onPointerLeave={() => setHover(null)}
        onFocus={() => setHover(points.length - 1)}
        onBlur={() => setHover(null)}
        onKeyDown={key}
        style={{ position: 'relative', cursor: 'crosshair', touchAction: 'pan-y', outline: 'none' }}
      >
        <svg viewBox={`0 0 ${W} ${H}`} preserveAspectRatio="none" style={{ width: '100%', height: `${H}px`, display: 'block' }}>
          <line x1="0" x2={W} y1={H - 0.5} y2={H - 0.5} stroke={BORDER} stroke-width="1" vector-effect="non-scaling-stroke" />
          <path d={d} fill="none" stroke={INK_SECONDARY} stroke-width="2" stroke-linejoin="round" vector-effect="non-scaling-stroke" />
          {hp && (
            <line x1={x(hover)} x2={x(hover)} y1="0" y2={H} stroke={INK_MUTED} stroke-width="1" vector-effect="non-scaling-stroke" />
          )}
        </svg>
        {hp && (
          <span
            style={{
              position: 'absolute',
              left: `calc(${(x(hover) / W) * 100}% - 4px)`,
              top: `${y(hp.v) - 4}px`,
              width: '8px',
              height: '8px',
              borderRadius: '50%',
              background: INK_PRIMARY,
              boxShadow: `0 0 0 2px ${SURFACE}`,
              pointerEvents: 'none',
            }}
          />
        )}
      </div>
    </div>
  )
}

function PowerSection({ apiBase }) {
  const [w, setW] = useState(null)

  useEffect(() => {
    const load = () => {
      fetch(`${apiBase}/api/power`)
        .then((r) => (r.ok ? r.json() : null))
        .then((v) => setW(v))
        .catch(() => setW(null))
    }
    load()
    const interval = setInterval(load, 60_000)
    return () => clearInterval(interval)
  }, [apiBase])

  if (!w || w.watts == null) return null
  const windowStart = Date.now() / 1000 - w.windowHours * 3600
  const span =
    w.since != null && w.since > windowStart + 3600
      ? `since ${formatBuildTime(new Date(w.since * 1000).toISOString())}`
      : `last ${w.windowHours} hours`
  const watts = (v) => (v == null ? '-' : `${v.toFixed(1)} W`)
  const p = { margin: '16px 0 0', fontSize: '13px', color: INK_SECONDARY, lineHeight: 1.6, maxWidth: '720px' }
  return (
    <section style={{ marginTop: '48px' }}>
      <h2 style={{ fontSize: '20px', fontWeight: 600, margin: '0 0 16px', color: INK_PRIMARY }}>Power</h2>
      <Card>
        <div style={{ display: 'flex', flexWrap: 'wrap', gap: '20px 32px' }}>
          <div style={{ flex: '1 1 200px', minWidth: 0 }}>
            <StatTile label="Now" value={watts(w.watts)} detail="all four Pis, from the wall" />
            <PowerChart label="last 24 hours" points={w.wattsHistory} unit=" W" digits={1} />
          </div>
          <div style={{ flex: '1 1 200px', minWidth: 0 }}>
            <StatTile label="Average" value={watts(w.avgWatts)} detail={`peak ${watts(w.maxWatts)}, ${span}`} />
            <PowerChart label="24 h average, 7 days" points={w.avgHistory} unit=" W" digits={1} withDate />
          </div>
          <div style={{ flex: '1 1 200px', minWidth: 0 }}>
            <StatTile
              label="Current"
              value={w.currentA != null ? `${w.currentA.toFixed(2)} A` : '-'}
              detail={w.powerFactor != null ? `power factor ${w.powerFactor.toFixed(2)}` : 'at the plug'}
            />
            <PowerChart label="24 h, 15 min averages" points={w.currentHistory} unit=" A" digits={3} />
          </div>
        </div>
        {/* Same three columns as the charts above; no charts here, a monthly
            figure from the average would only repeat the average's line. */}
        <div style={{ display: 'flex', flexWrap: 'wrap', gap: '20px 32px', marginTop: '24px' }}>
          <div style={{ flex: '1 1 200px', minWidth: 0 }}>
            <StatTile
              label="A month"
              value={w.monthKWh != null ? `${w.monthKWh.toFixed(1)} kWh` : '-'}
              detail="at the average above"
            />
          </div>
          <div style={{ flex: '1 1 200px', minWidth: 0 }}>
            <StatTile
              label="Cost a month"
              value={w.monthCostGBP != null ? `£${w.monthCostGBP.toFixed(2)}` : '-'}
              detail={`at ${(w.tariffGBPPerKWh * 100).toFixed(2)}p per kWh`}
            />
          </div>
          <div style={{ flex: '1 1 200px', minWidth: 0 }} />
        </div>
        <p style={p}>
          A Pi 4 can't measure its own power use, so a metering smart plug sits in front of the USB hub that feeds
          the whole cluster. Home Assistant reads it over Matter, and Prometheus reads Home Assistant once a minute.
          The figure includes the hub and the power supplies' losses: it's what the electricity bill sees. The
          current is higher than the watts suggest because the power supplies draw it in short pulses ( a power
          factor of about 0.5 ); the bill counts the watts.
        </p>
      </Card>
      {w.floorWatts != null && <WattsBreakdown w={w} />}
    </section>
  )
}

// Where the watts go: the plug sees one number, so the CPU time each
// namespace used is priced at the measured watts per busy core, and what
// CPU doesn't explain is the floor ( monitoring/home-power-rules.yaml ).
function WattsBreakdown({ w }) {
  const joules = (j) => (j >= 1 ? `${j.toFixed(1)} J` : `${(j * 1000).toFixed(0)} mJ`)
  const row = { display: 'flex', justifyContent: 'space-between', gap: '12px', fontSize: '13px', padding: '4px 0', borderBottom: `1px solid ${BORDER}` }
  return (
    <div style={{ marginTop: '16px' }}>
      <Card>
        <div style={{ display: 'flex', flexWrap: 'wrap', gap: '20px 32px' }}>
          <div style={{ flex: '1 1 200px', minWidth: 0 }}>
            <StatTile
              label="Standing still"
              value={`${w.floorWatts.toFixed(1)} W`}
              detail={w.cpuWatts != null ? `of the average; the work itself ${w.cpuWatts.toFixed(1)} W` : 'the floor, 24 h average'}
            />
          </div>
          <div style={{ flex: '1 1 200px', minWidth: 0 }}>
            <StatTile
              label="A request"
              value={w.joulesPerRequest != null ? joules(w.joulesPerRequest) : '-'}
              detail={
                w.joulesPerRequestAllIn != null
                  ? `${joules(w.joulesPerRequestAllIn)} with the floor shared out, ${Math.round(w.requests24h).toLocaleString('en-GB')} requests a day`
                  : 'Kong and the public apps'
              }
            />
          </div>
          <div style={{ flex: '1 1 200px', minWidth: 0 }}>
            <StatTile
              label="The last release"
              value={w.lastRelease ? joules(w.lastRelease.joules) : '-'}
              detail={
                w.lastRelease
                  ? `extra, over its ${Math.round(w.lastRelease.seconds / 60)} min canary analysis`
                  : 'no release in the last week'
              }
            />
          </div>
        </div>
        {w.byNamespace && w.byNamespace.length > 0 && (
          <div style={{ marginTop: '20px', maxWidth: '420px' }}>
            <div style={{ fontSize: '12px', color: INK_MUTED, marginBottom: '6px' }}>Work by namespace, 24 h average</div>
            {w.byNamespace.map((n) => (
              <div key={n.namespace} style={row}>
                <span style={{ color: INK_PRIMARY, overflow: 'hidden', textOverflow: 'ellipsis' }}>{n.namespace}</span>
                <span style={{ color: INK_SECONDARY, fontVariantNumeric: 'tabular-nums' }}>{(n.watts * 1000).toFixed(0)} mW</span>
              </div>
            ))}
          </div>
        )}
        <p style={{ margin: '16px 0 0', fontSize: '13px', color: INK_SECONDARY, lineHeight: 1.6, maxWidth: '720px' }}>
          The plug can't say who used what. A measured load ( four cores busy for ten minutes ) says what a busy
          core adds at the wall; each namespace's CPU time is priced at that, and what CPU doesn't explain is the
          floor: four idle Pis, the USB hub and the power supplies' losses. Most of the bill is standing still. A
          request's own share is Kong's and the public apps' energy over the day's requests; the release is the
          extra CPU its canary analysis used, against the same length of time just before it. The builds run on
          GitHub's machines, not here.
        </p>
      </Card>
    </div>
  )
}

function HowItWorksSection({ apiBase }) {
  const p = { margin: '0 0 12px', fontSize: '14px', color: INK_SECONDARY, lineHeight: 1.6 }
  return (
    <section style={{ marginTop: '48px' }}>
      <h2 style={{ fontSize: '20px', fontWeight: 600, margin: '0 0 16px', color: INK_PRIMARY }}>How this page works</h2>
      <Card>
        <ArchitectureDiagram />
        <div style={{ marginTop: '20px', maxWidth: '720px' }}>
          <p style={p}>
            <strong style={{ color: INK_PRIMARY }}>No database.</strong> A Python CronJob checks each service every 5
            minutes and writes the last 24 hours of results, plus a daily summary for the last 30 days, into a
            ConfigMap. The Go API mounts that ConfigMap read-only and serves it from memory, so there is nothing to
            back up or migrate.
          </p>
          <p style={p}>
            <strong style={{ color: INK_PRIMARY }}>No new agent for the node readings.</strong> The cluster already runs
            Prometheus with node-exporter on every Pi, so the API sends a few fixed PromQL queries and caches the
            answer for 15 seconds. Nodes show up as "Pi #N" rather than hostnames or IPs.
          </p>
          <p style={p}>
            <strong style={{ color: INK_PRIMARY }}>Standard Kubernetes routing.</strong> Requests come through
            Cloudflare to nginx on a small VPS, then over Tailscale to Kong, which implements the Gateway API in front
            of the apps. Every Pi runs its own Kong gateway and nginx spreads requests over all four, so a Pi that
            dies takes no requests down with it.
          </p>
          <p style={{ ...p, margin: 0 }}>
            <strong style={{ color: INK_PRIMARY }}>Watched from inside and outside.</strong> Prometheus reads the
            check results from the API and turns them into SLO burn-rate alerts, which two Alertmanagers on
            different Pis send to my phone. A checker inside the cluster can't report
            the cluster being down, so a probe on the VPS tests the public path every 2 minutes, and Alertmanager
            sends a constant "still alive" heartbeat. Both report to{' '}
            <a href="https://runguard.smega.eu" target="_blank" rel="noreferrer" style={{ color: INK_PRIMARY }}>
              RunGuard
            </a>
            , my own heartbeat monitor, which runs outside the cluster and alerts when they stop. The cluster checks
            the VPS in return. Every one of those alerts reaches me through ntfy, so the VPS also reads a check message
            back from ntfy every 5 minutes and sends an email when none has arrived for 45. Logs and traces from the API and the checker go to Loki and Tempo, so a slow request
            can be followed from its log line to its trace.
          </p>
          <p style={{ ...p, margin: '12px 0 0' }}>
            <strong style={{ color: INK_PRIMARY }}>Rebuilt from git in about 10 minutes.</strong> Flux applies this
            repo to the cluster, secrets included (encrypted with SOPS). To prove nothing lives only in the cluster, I
            rebuilt it from scratch: an empty k3s, two keys, then Flux. Every app was running after 9.6 minutes
            (2026-11-18; reinstalling the Pis themselves not included). The first attempt never finished: three things
            existed only on the live cluster, and they are in git now.
          </p>
          <h3 style={{ fontSize: '15px', fontWeight: 600, margin: '24px 0 8px', color: INK_PRIMARY }}>How a new version gets here</h3>
          <DeployDiagram />
          <p style={{ ...p, margin: '0 0 12px' }}>
            <strong style={{ color: INK_PRIMARY }}>Built, scanned and signed.</strong> GitHub Actions builds each
            image for arm64, scans it with Trivy, where a fixable critical vulnerability stops the build, and pushes
            it to a private registry with a signature and an SBOM. Flux notices the new tag, writes it into the repo and
            applies it. The cluster checks the signature before it starts any of my images and refuses one it can't
            verify. If the check itself times out, the pod is let in and an alert says so.
          </p>
          <p style={{ ...p, margin: 0 }}>
            <strong style={{ color: INK_PRIMARY }}>New versions go out as canaries.</strong> A new build of this page
            starts next to the live one and gets checked before any visitor sees it, then takes 10% more of the traffic
            every 30 seconds up to half, and only then replaces the old version (Flagger, about 4 minutes). If a check
            fails three times, it is rolled back by itself. I tested that with a deliberately broken build: it never got
            a single visitor (2026-11-19).
          </p>
          <p style={{ ...p, margin: '16px 0 0' }}>
            Source code, manifests and the full setup:{' '}
            <a href="https://github.com/smega/raspberry-k3s" target="_blank" rel="noreferrer" style={{ color: INK_PRIMARY, fontWeight: 500 }}>
              github.com/smega/raspberry-k3s
            </a>
          </p>
        </div>
        <LastDeploy />
        <LastRelease apiBase={apiBase} />
        <DeployFreeze apiBase={apiBase} />
      </Card>
    </section>
  )
}

// Same Buttondown list and links as smega.eu. The embed form is a plain
// HTML POST; the hidden tag marks subscribers who came from this page.
const BUTTONDOWN_USER = 'smega'
const AUTHOR_LINKS = [
  { label: 'smega.eu', href: 'https://smega.eu' },
  { label: 'GitHub', href: 'https://github.com/smega' },
  { label: 'LinkedIn', href: 'https://www.linkedin.com/in/szabolcs-mega-822b6a63/' },
  { label: 'Cluster dashboard', href: 'https://cluster.smega.eu' },
]

function AuthorSection() {
  return (
    <section style={{ marginTop: '48px' }}>
      <Card>
        <div style={{ display: 'flex', flexWrap: 'wrap', gap: '20px 32px', alignItems: 'center', justifyContent: 'space-between' }}>
          <div style={{ flex: '1 1 320px', minWidth: 0 }}>
            <div style={{ fontWeight: 600, fontSize: '16px', color: INK_PRIMARY, marginBottom: '6px' }}>
              Built and run by Szabolcs Mega
            </div>
            <p style={{ margin: '0 0 12px', fontSize: '14px', color: INK_SECONDARY, lineHeight: 1.6 }}>
              Senior SRE / DevOps engineer in Bristol. This cluster is my home lab; at work I've spent years
              running infrastructure as a team of one. I write about it: costs, migrations, incidents, and AI
              tools in day-to-day ops.
            </p>
            <div style={{ display: 'flex', flexWrap: 'wrap', gap: '6px 16px', fontSize: '13px' }}>
              {AUTHOR_LINKS.map((l) => (
                <a key={l.href} href={l.href} target="_blank" rel="noreferrer" style={{ color: INK_PRIMARY }}>
                  {l.label}
                </a>
              ))}
            </div>
          </div>

          <form
            action={`https://buttondown.com/api/emails/embed-subscribe/${BUTTONDOWN_USER}`}
            method="post"
            style={{ flex: '1 1 280px', maxWidth: '400px', minWidth: 0 }}
          >
            <div style={{ fontSize: '13px', color: INK_SECONDARY, marginBottom: '8px' }}>
              A practical post every week, no fluff.
            </div>
            <input type="hidden" name="tag" value="status-page" />
            <div style={{ display: 'flex', gap: '8px' }}>
              <input
                type="email"
                name="email"
                required
                placeholder="you@company.com"
                aria-label="Email address"
                style={{
                  flex: '1 1 auto',
                  minWidth: 0,
                  padding: '8px 12px',
                  fontSize: '14px',
                  border: `1px solid ${BORDER}`,
                  borderRadius: '10px',
                  background: PAGE,
                  color: INK_PRIMARY,
                }}
              />
              <button
                type="submit"
                style={{
                  padding: '8px 16px',
                  fontSize: '14px',
                  fontWeight: 500,
                  border: 'none',
                  borderRadius: '10px',
                  background: INK_PRIMARY,
                  color: SURFACE,
                  cursor: 'pointer',
                }}
              >
                Subscribe
              </button>
            </div>
          </form>
        </div>
      </Card>
    </section>
  )
}

// Same footer as smega.eu (icons, copy, links), restyled with inline styles.
const FOOTER_ICONS = {
  email:
    'M4 5h16a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V7a2 2 0 0 1 2-2Zm0 2v.217l8 4.8 8-4.8V7H4Zm0 2.783V17h16v-7.217l-7.445 4.47a2 2 0 0 1-2.11 0L4 9.783Z',
  github:
    'M12 2C6.477 2 2 6.486 2 12.021c0 4.418 2.865 8.166 6.839 9.489.5.093.683-.217.683-.483 0-.238-.009-.868-.013-1.703-2.782.605-3.369-1.343-3.369-1.343-.455-1.158-1.11-1.466-1.11-1.466-.908-.622.069-.61.069-.61 1.004.071 1.532 1.034 1.532 1.034.892 1.534 2.341 1.09 2.91.834.091-.649.35-1.09.636-1.34-2.221-.254-4.555-1.115-4.555-4.962 0-1.096.39-1.993 1.029-2.695-.103-.253-.446-1.272.098-2.65 0 0 .84-.27 2.75 1.029A9.564 9.564 0 0 1 12 6.844c.85.004 1.705.115 2.504.337 1.909-1.299 2.748-1.029 2.748-1.029.546 1.378.203 2.397.1 2.65.64.702 1.027 1.599 1.027 2.695 0 3.857-2.337 4.705-4.566 4.955.359.31.678.921.678 1.856 0 1.34-.012 2.421-.012 2.75 0 .268.18.58.688.481A9.52 9.52 0 0 0 22 12.021C22 6.486 17.523 2 12 2Z',
  linkedin:
    'M4.983 3.5C4.983 4.604 4.089 5.5 2.983 5.5 1.878 5.5 1 4.604 1 3.5 1 2.395 1.878 1.5 2.983 1.5 4.089 1.5 4.983 2.395 4.983 3.5ZM5 8H1v15h4V8Zm6.5 0H7.5v15h4v-8.062c0-2.246 1.163-3.438 2.993-3.438 1.383 0 2.507.968 2.507 2.938V23H21v-8.938C21 10.072 19.087 8 16.256 8c-1.88 0-3.19.797-3.756 1.723h-.05V8Z',
}

const FOOTER_LINKS = [
  { label: 'Email', href: 'mailto:smega@smega.eu', icon: 'email' },
  { label: 'GitHub', href: 'https://github.com/smega', icon: 'github' },
  { label: 'LinkedIn', href: 'https://www.linkedin.com/in/szabolcs-mega-822b6a63/', icon: 'linkedin' },
]

function Footer() {
  const year = new Date().getFullYear()
  return (
    <footer style={{ borderTop: `1px solid ${BORDER}`, background: 'rgba(255,255,255,0.8)' }}>
      <div
        style={{
          maxWidth: '1100px',
          margin: '0 auto',
          padding: '16px 20px',
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'space-between',
          gap: '16px',
          fontSize: '12px',
          color: INK_MUTED,
        }}
      >
        <div style={{ display: 'flex', flexDirection: 'column', gap: '4px' }}>
          <span>
            &copy; {year} <a href="https://smega.eu" style={{ color: 'inherit' }}>Szabolcs Mega</a>.
          </span>
          <span>Built, run and broken (then fixed) by one person.</span>
        </div>

        <div style={{ display: 'flex', alignItems: 'center', gap: '12px' }}>
          {FOOTER_LINKS.map((l) => (
            <a
              key={l.label}
              href={l.href}
              aria-label={l.label}
              {...(l.href.startsWith('http') ? { target: '_blank', rel: 'noreferrer' } : {})}
              style={{
                display: 'inline-flex',
                alignItems: 'center',
                justifyContent: 'center',
                width: '28px',
                height: '28px',
                borderRadius: '50%',
                border: `1px solid ${BORDER}`,
                color: INK_SECONDARY,
              }}
            >
              <svg viewBox="0 0 24 24" aria-hidden="true" style={{ width: '14px', height: '14px' }}>
                <path d={FOOTER_ICONS[l.icon]} fill="currentColor" />
              </svg>
            </a>
          ))}
        </div>
      </div>
    </footer>
  )
}

// Every own image running in the cluster, by the digest that runs, from
// status-api's /api/supply-chain ( Prometheus: kube-state-metrics for
// what runs, Trivy Operator for what is wrong with it ).
function SupplyChainView({ apiBase }) {
  const [d, setD] = useState(null)
  const [error, setError] = useState(false)
  useEffect(() => {
    fetch(`${apiBase}/api/supply-chain`)
      .then((r) => (r.ok ? r.json() : Promise.reject(new Error(r.status))))
      .then(setD, () => setError(true))
  }, [apiBase])

  const day = (ts) =>
    new Date(ts * 1000).toLocaleDateString('en-GB', { day: 'numeric', month: 'short', year: 'numeric', timeZone: 'UTC' })
  const p = { margin: '0 0 12px', fontSize: '14px', color: INK_SECONDARY, lineHeight: 1.6 }
  const th = { textAlign: 'left', fontWeight: 500, color: INK_MUTED, fontSize: '12px', padding: '0 16px 8px 0', whiteSpace: 'nowrap' }
  const td = { padding: '10px 16px 10px 0', borderTop: `1px solid ${BORDER}`, verticalAlign: 'top', fontSize: '13px', color: INK_SECONDARY }
  const link = { color: INK_PRIMARY }
  const repoLink = (path) => `https://github.com/smega/raspberry-k3s/blob/main/${path}`

  const images = d ? d.images || [] : []
  const verified = images.filter((i) => i.verifiedAtAdmission).length
  const fixable = images.reduce((n, i) => n + i.critical + i.high, 0)
  const tp = d ? d.thirdParty : null

  return (
    <>
      <PageIntro title="Supply chain">
        Every image of mine that runs here, by the digest that is actually running: which commit it was built from,
        whether the cluster checked where it came from before starting it, and what is known to be wrong with it.
      </PageIntro>
      {error && <p style={{ color: CRITICAL, fontSize: '14px' }}>Could not load the supply chain.</p>}
      {!d && !error && <p style={{ color: INK_MUTED, fontSize: '14px' }}>Loading...</p>}
      {d && (
        <>
          <Card>
            <div style={{ display: 'flex', flexWrap: 'wrap', gap: '20px 32px' }}>
              <StatTile label="Own images running" value={images.length} detail="distinct digests, all namespaces" />
              <StatTile
                label="Checked at admission"
                value={`${verified} of ${images.length}`}
                detail="signature, SBOM and provenance"
              />
              <StatTile
                label="Fixable HIGH or CRITICAL"
                value={fixable}
                detail={fixable ? 'in my images, fix released upstream' : 'in my images'}
              />
              {tp && (
                <StatTile
                  label="Third-party images"
                  value={tp.images}
                  detail={`${tp.withCritical} with a fixable CRITICAL, ${tp.withHigh} with a fixable HIGH`}
                />
              )}
            </div>
          </Card>

          <section style={{ marginTop: '32px' }}>
            <Card>
              <div style={{ overflowX: 'auto' }}>
                <table style={{ borderCollapse: 'collapse', width: '100%', minWidth: '640px' }}>
                  <thead>
                    <tr>
                      <th style={th}>Image</th>
                      <th style={th}>Built</th>
                      <th style={th}>From</th>
                      <th style={th}>Runs in</th>
                      <th style={th}>Checked at admission</th>
                      <th style={th}>Fixable CVEs</th>
                    </tr>
                  </thead>
                  <tbody>
                    {images.map((i) => (
                      <tr key={i.digest}>
                        <td style={td}>
                          <div style={{ color: INK_PRIMARY, fontWeight: 500 }}>{i.name}</div>
                          <div style={{ fontFamily: 'ui-monospace, monospace', fontSize: '11px', color: INK_MUTED }}>
                            {i.digest.slice(0, 19)}...
                          </div>
                        </td>
                        <td style={{ ...td, whiteSpace: 'nowrap' }}>{i.builtAt ? day(i.builtAt) : '-'}</td>
                        <td style={td}>
                          {i.commit ? (
                            <a href={`https://github.com/${i.repo}/commit/${i.commit}`} style={link}>
                              {i.repo.split('/')[1]}@{i.commit}
                            </a>
                          ) : (
                            '-'
                          )}
                        </td>
                        <td style={td}>{i.namespaces.join(', ')}</td>
                        <td style={td}>
                          {i.verifiedAtAdmission ? (
                            <span style={{ color: GOOD, fontWeight: 500 }}>✓ verified</span>
                          ) : (
                            <span>signed in CI, not checked here</span>
                          )}
                        </td>
                        <td style={td}>
                          {i.critical + i.high === 0 ? (
                            <span style={{ color: GOOD, fontWeight: 500 }}>none</span>
                          ) : (
                            <span style={{ color: CRITICAL, fontWeight: 500 }}>
                              {[i.critical && `${i.critical} critical`, i.high && `${i.high} high`].filter(Boolean).join(', ')}
                            </span>
                          )}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </Card>
          </section>

          <section style={{ marginTop: '48px' }}>
            <h2 style={{ fontSize: '20px', fontWeight: 600, margin: '0 0 16px', color: INK_PRIMARY }}>How it works</h2>
            <Card>
              <div style={{ maxWidth: '720px' }}>
                <p style={p}>
                  <strong style={{ color: INK_PRIMARY }}>Built in one place.</strong> Every image is built by one GitHub
                  Actions workflow on the main branch, for arm64, tagged with its build time and commit. The same job
                  signs it with cosign, keyless: the certificate names that workflow, and the signature goes into
                  Sigstore's public transparency log. It also attaches two attestations: an SBOM ( SPDX, every package
                  in the image ) and SLSA provenance ( which workflow built it, from which commit ).
                </p>
                <p style={p}>
                  <strong style={{ color: INK_PRIMARY }}>Checked before it runs.</strong> In the namespaces that serve
                  the public, a policy controller checks all three at admission: the signature, the SBOM and the
                  provenance, and that the builder is that workflow on main. An image pushed by hand, built from a
                  branch, or signed by anyone else is rejected ({' '}
                  <a href={repoLink('image-policies/raspberry-images.yaml')} style={link}>
                    signature policy
                  </a>
                  ,{' '}
                  <a href={repoLink('image-policies/raspberry-attestations.yaml')} style={link}>
                    attestation policy
                  </a>{' '}
                  ). The monitoring tools run elsewhere: signed by the same workflow, not checked again at start.
                </p>
                <p style={{ ...p, margin: 0 }}>
                  <strong style={{ color: INK_PRIMARY }}>Rescanned every day.</strong> Trivy Operator scans every
                  running image daily, mine and third-party, and counts the HIGH and CRITICAL vulnerabilities that
                  already have a fix. One in my images is an alert to my phone: rebuilding picks up the fixed packages.
                  Third-party images wait for their upstream release.
                </p>
              </div>
            </Card>
          </section>
        </>
      )}
    </>
  )
}

// Views behind a hash ("#cluster"), so each has its own shareable URL
// without needing a router or server-side routes.
const TABS = [
  { id: 'services', label: 'Services', hash: '' },
  { id: 'cluster', label: 'Cluster', hash: '#cluster' },
  { id: 'supply', label: 'Supply chain', hash: '#supply-chain' },
  { id: 'incidents', label: 'Incidents', hash: '#incidents' },
  { id: 'gamedays', label: 'Game days', hash: '#game-days' },
]

function tabFromHash() {
  const t = TABS.find((t) => t.hash && t.hash === window.location.hash)
  return t ? t.id : 'services'
}

function useTab() {
  const [tab, setTab] = useState(tabFromHash)
  useEffect(() => {
    const onHash = () => {
      setTab(tabFromHash())
      window.scrollTo(0, 0)
    }
    window.addEventListener('hashchange', onHash)
    return () => window.removeEventListener('hashchange', onHash)
  }, [])
  return tab
}

function SiteHeader({ tab }) {
  return (
    <header style={{ borderBottom: `1px solid ${BORDER}`, background: SURFACE }}>
      <div
        style={{
          maxWidth: '1100px',
          margin: '0 auto',
          padding: '12px 20px',
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'space-between',
          gap: '12px 20px',
          flexWrap: 'wrap',
        }}
      >
        <a href="#" style={{ display: 'flex', alignItems: 'center', gap: '10px', textDecoration: 'none', color: INK_PRIMARY }}>
          <img src="/favicon.svg?v=2" alt="" width="28" height="28" style={{ display: 'block' }} />
          <span style={{ fontWeight: 600, fontSize: '15px' }}>
            Szabolcs Mega <span style={{ color: INK_MUTED, fontWeight: 400 }}>/ status</span>
          </span>
        </a>
        {/* Wraps on a phone: five links don't fit in 390 px. */}
        <nav style={{ display: 'flex', alignItems: 'center', flexWrap: 'wrap', gap: '4px', minWidth: 0 }}>
          {TABS.map((t) => {
            const active = t.id === tab
            return (
              <a
                key={t.id}
                href={t.hash || '#'}
                aria-current={active ? 'page' : undefined}
                style={{
                  padding: '6px 12px',
                  borderRadius: '999px',
                  fontSize: '14px',
                  textDecoration: 'none',
                  background: active ? INK_PRIMARY : 'transparent',
                  color: active ? SURFACE : INK_SECONDARY,
                }}
              >
                {t.label}
              </a>
            )
          })}
          <a href="https://smega.eu" style={{ padding: '6px 12px', fontSize: '14px', color: INK_SECONDARY, textDecoration: 'none' }}>
            smega.eu ↗
          </a>
        </nav>
      </div>
    </header>
  )
}

function PageIntro({ title, children }) {
  return (
    <div style={{ marginBottom: '28px' }}>
      <h1 style={{ fontSize: '28px', fontWeight: 600, margin: '0 0 10px', color: INK_PRIMARY }}>{title}</h1>
      <p style={{ margin: 0, color: INK_SECONDARY, lineHeight: 1.6, maxWidth: '620px' }}>{children}</p>
    </div>
  )
}

function ServicesView({ apiBase }) {
  const [data, setData] = useState(null)
  const [error, setError] = useState('')

  useEffect(() => {
    const load = () => {
      fetch(`${apiBase}/api/status`)
        .then((r) => {
          if (!r.ok) throw new Error(`HTTP ${r.status}`)
          return r.json()
        })
        .then((d) => {
          setData(d)
          setError('')
        })
        .catch((err) => setError(err.message))
    }
    load()
    const interval = setInterval(load, 60_000)
    return () => clearInterval(interval)
  }, [apiBase])

  const summary = useMemo(() => {
    if (!data) return null
    const down = data.services.filter((s) => !s.ok)
    if (down.length === 0) return { color: GOOD, text: 'All systems operational' }
    if (down.length === data.services.length) return { color: CRITICAL, text: 'All systems down' }
    return { color: CRITICAL, text: `${down.length} of ${data.services.length} services ${down.length > 1 ? 'are' : 'is'} having issues` }
  }, [data])

  return (
    <>
      <PageIntro title="Service status">
        The small services I run myself, checked every 5 minutes by a Kubernetes CronJob on my home Raspberry Pi
        cluster. Each strip is the last 24 hours of checks. Every service has a 99.5% availability target (SLO)
        over 30 days, which allows about 3.6 hours of downtime: the error budget shows how much of that is left.
      </PageIntro>

      {error && (
        <div
          style={{
            marginBottom: '20px',
            padding: '12px 14px',
            border: `1px solid ${CRITICAL}33`,
            background: SURFACE,
            borderRadius: '10px',
            color: INK_PRIMARY,
            fontSize: '14px',
          }}
        >
          Failed to load status: {error}
        </div>
      )}

      {!data && !error && <div style={{ color: INK_SECONDARY }}>Loading…</div>}

      {data && (
        <>
          {summary && (
            <div
              style={{
                display: 'flex',
                alignItems: 'center',
                gap: '10px',
                marginBottom: '24px',
                padding: '14px 16px',
                borderRadius: '10px',
                background: SURFACE,
                border: `1px solid ${BORDER}`,
                color: INK_PRIMARY,
                fontWeight: 500,
              }}
            >
              <span style={{ width: '10px', height: '10px', borderRadius: '50%', background: summary.color, display: 'inline-block', flexShrink: 0 }} />
              {summary.text}
            </div>
          )}

          <div
            style={{
              display: 'grid',
              gridTemplateColumns: 'repeat(auto-fit, minmax(260px, 1fr))',
              gap: '14px',
              marginBottom: '24px',
            }}
          >
            {data.services.map((s) => (
              <ServiceCard key={s.name} s={s} />
            ))}
          </div>

          <BadgesSection apiBase={apiBase} services={data.services} />

          <div style={{ fontSize: '12px', color: INK_MUTED }}>
            Last checked: {data.generatedAt} · Monitored from inside and outside the cluster ·{' '}
            <a href="#cluster" style={{ color: INK_SECONDARY }}>
              How
            </a>
          </div>
          <WatchersLine watchers={data.watchers} />
        </>
      )}

      <p style={{ marginTop: '40px', fontSize: '14px', color: INK_SECONDARY }}>
        What broke and what changed afterwards:{' '}
        <a href="#incidents" style={{ color: INK_PRIMARY, fontWeight: 500 }}>
          incident log
        </a>
      </p>
    </>
  )
}

function ClusterView({ apiBase }) {
  return (
    <>
      <h1 style={{ fontSize: '28px', fontWeight: 600, margin: '0 0 10px', color: INK_PRIMARY }}>Raspberry Pi cluster</h1>
      <NodesSection apiBase={apiBase} />
      <DeliverySection apiBase={apiBase} />
      <DriftSection apiBase={apiBase} />
      <RecoverySection apiBase={apiBase} />
      <TrafficSection apiBase={apiBase} />
      <PowerSection apiBase={apiBase} />
      <HowItWorksSection apiBase={apiBase} />
    </>
  )
}

function App() {
  const apiBase = useMemo(() => window.__STATUS_API_BASE__ || 'https://api-status.smega.eu', [])
  const tab = useTab()

  return (
    <>
      <SiteHeader tab={tab} />
      <main style={{ maxWidth: '1100px', margin: '0 auto', padding: '40px 20px 60px' }}>
        {tab === 'cluster' ? (
          <ClusterView apiBase={apiBase} />
        ) : tab === 'supply' ? (
          <SupplyChainView apiBase={apiBase} />
        ) : tab === 'incidents' ? (
          <IncidentsView />
        ) : tab === 'gamedays' ? (
          <GameDaysView />
        ) : (
          <ServicesView apiBase={apiBase} />
        )}
        <AuthorSection />
      </main>
      <Footer />
    </>
  )
}

render(<App />, document.getElementById('app'))
// Measuring the page mustn't slow it: the RUM code is its own chunk,
// fetched once the page has loaded. web-vitals still sees LCP and the
// rest, the browser keeps those entries ( buffered ).
window.addEventListener('load', () =>
  import('./rum.js').then((m) => m.startRUM(window.__STATUS_API_BASE__ || 'https://api-status.smega.eu')),
)
