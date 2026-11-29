package main

// What reached the phone: Alertmanager posts here on every ntfy
// notification it sends ( same receivers, same grouping, after
// inhibition ), so counting the posts counts the messages. Prometheus has
// the alerts, not the notifications; the weekly audit ( audit.go ) needs
// both.

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
)

type notifyKey struct{ alertname, severity, receiver string }

type counter struct {
	mu sync.Mutex
	n  map[notifyKey]uint64
	// More series on the same page ( drift.go ).
	extra func(*strings.Builder)
}

// record counts one notification per alert name in it: a group holds one
// name ( group_by alertname ), its alerts are one message.
func (c *counter) record(h webhook) {
	c.mu.Lock()
	defer c.mu.Unlock()
	seen := map[notifyKey]bool{}
	for _, a := range h.Alerts {
		if a.Status != "firing" {
			continue
		}
		k := notifyKey{a.Labels["alertname"], a.Labels["severity"], h.Receiver}
		if !seen[k] {
			seen[k] = true
			c.n[k]++
		}
	}
}

func escapeLabel(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(s)
}

func (c *counter) serve(w http.ResponseWriter, _ *http.Request) {
	c.mu.Lock()
	keys := make([]notifyKey, 0, len(c.n))
	for k := range c.n {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return fmt.Sprint(keys[i]) < fmt.Sprint(keys[j]) })
	var b strings.Builder
	b.WriteString("# HELP alert_diagnostics_up 1 while this service runs; the audit reads since when.\n")
	b.WriteString("# TYPE alert_diagnostics_up gauge\nalert_diagnostics_up 1\n")
	b.WriteString("# HELP alert_diagnostics_notifications_total Notifications Alertmanager sent to ntfy, per alert name.\n")
	b.WriteString("# TYPE alert_diagnostics_notifications_total counter\n")
	for _, k := range keys {
		fmt.Fprintf(&b, "alert_diagnostics_notifications_total{alertname=\"%s\",severity=\"%s\",receiver=\"%s\",status=\"firing\"} %d\n",
			escapeLabel(k.alertname), escapeLabel(k.severity), escapeLabel(k.receiver), c.n[k])
	}
	c.mu.Unlock()
	if c.extra != nil {
		c.extra(&b)
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	w.Write([]byte(b.String()))
}
