// Real user monitoring: how this page loads in the visitor's browser, the
// Web Vitals, sent to status-api once when the tab is hidden ( backend/rum.go ).
// No cookie, no id, nothing about the visitor: only the three numbers
// Google calls the Core Web Vitals ( LCP, INP, CLS ).
// Only from the real page: a preview or a dev server would skew them.
import { onCLS, onINP, onLCP } from 'web-vitals'

export function startRUM(apiBase) {
  if (window.location.origin !== 'https://status.smega.eu' || !navigator.sendBeacon) return
  const latest = new Map()
  // ms, whole; CLS has no unit, three decimals
  const keep = (m) => latest.set(m.name, m.name === 'CLS' ? Math.round(m.value * 1000) / 1000 : Math.round(m.value))
  for (const on of [onCLS, onINP, onLCP]) on(keep)
  const send = () => {
    if (document.visibilityState !== 'hidden' || latest.size === 0) return
    const body = JSON.stringify([...latest].map(([n, v]) => ({ n, v })))
    latest.clear()
    // text/plain: a simple request, no CORS preflight for a beacon.
    navigator.sendBeacon(`${apiBase}/api/rum`, new Blob([body], { type: 'text/plain' }))
  }
  // web-vitals reports LCP, CLS and INP on this same event; it registered
  // first, so its values are in before this sends.
  document.addEventListener('visibilitychange', send)
}
