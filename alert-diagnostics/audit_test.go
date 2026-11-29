package main

import (
	"strings"
	"testing"
	"time"
)

func TestRuns(t *testing.T) {
	// 3 minutes, a gap, 1 minute.
	got := runs([]int64{0, 60, 120, 600}, time.Minute)
	if len(got) != 2 || got[0] != 3*time.Minute || got[1] != time.Minute {
		t.Fatalf("runs = %v", got)
	}
	if len(runs(nil, time.Minute)) != 0 {
		t.Fatal("no samples, no runs")
	}
}

func series(name, sev string, ts ...int64) rangeSeries {
	s := rangeSeries{Metric: map[string]string{"alertname": name, "severity": sev}}
	for _, t := range ts {
		s.Values = append(s.Values, [2]any{float64(t), "1"})
	}
	return s
}

func TestCollect(t *testing.T) {
	end := time.Unix(100000, 0)
	stats := collect([]rangeSeries{
		series("Flappy", "warning", 0, 60),
		series("Flappy", "warning", 3600),
		series("Flappy", "critical", 7200),
		// still firing at the end: counted, not short
		series("Stuck", "warning", 99880, 99940, 100000),
	}, end, time.Minute)
	f := stats["Flappy"]
	if f.runs != 3 || f.short != 3 || f.severity != "critical" || f.longest != 2*time.Minute {
		t.Errorf("Flappy = %+v", f)
	}
	s := stats["Stuck"]
	if s.runs != 1 || s.short != 0 || !s.ongoing {
		t.Errorf("Stuck = %+v", s)
	}
}

func TestAuditReport(t *testing.T) {
	stats := map[string]*alertStats{
		"Flappy": {name: "Flappy", severity: "warning", runs: 4, short: 3, longest: 12 * time.Minute, messages: 4},
		"Stuck":  {name: "Stuck", severity: "critical", runs: 1, longest: 30 * time.Hour, ongoing: true, messages: 7},
	}
	got := auditReport(stats, true)
	for _, want := range []string{
		"2 alerts fired 5 times; 3 of those were over within 10 minutes.",
		"Messages to the phone: 11 ( 7 critical ).",
		"- Flappy: 4 times, 3 short",
		"- Stuck: 30h, still firing",
		"- Stuck ( critical ): 1, 0, 30h, 7",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("report lacks %q:\n%s", want, got)
		}
	}
	if !strings.Contains(auditReport(stats, false), "not the whole week") {
		t.Error("a partial count should say so")
	}
	if auditReport(nil, true) != "No warning or critical alert fired in the last 7 days." {
		t.Error("empty week")
	}
}

func TestCounter(t *testing.T) {
	c := &counter{n: map[notifyKey]uint64{}}
	c.record(webhook{Receiver: "ntfy-warning", Alerts: []alert{
		{Status: "firing", Labels: map[string]string{"alertname": "A", "severity": "warning"}},
		{Status: "firing", Labels: map[string]string{"alertname": "A", "severity": "warning"}},
		{Status: "resolved", Labels: map[string]string{"alertname": "B", "severity": "warning"}},
	}})
	if c.n[notifyKey{"A", "warning", "ntfy-warning"}] != 1 || len(c.n) != 1 {
		t.Errorf("one message for A, none for the resolved B: %v", c.n)
	}
}

func TestButtonsFor(t *testing.T) {
	b := buttonsFor(alert{Labels: map[string]string{"alertname": "KubePodCrashLooping", "namespace": "public-demo", "pod": "status-api-primary-c49c86cc5-psgnv"}})
	if len(b) != 2 || b[0].Target != "public-demo/status-api-primary" || b[1].Target != "KubePodCrashLooping/public-demo" {
		t.Errorf("pod alert: %+v", b)
	}
	b = buttonsFor(alert{Labels: map[string]string{"alertname": "NodeAutoCordoned", "node": "kube-slave2"}})
	if len(b) != 2 || b[0].Action != "uncordon" || b[1].Target != "NodeAutoCordoned" {
		t.Errorf("node alert: %+v", b)
	}
}

func TestParseRenovateTitle(t *testing.T) {
	cases := map[string][2]string{
		"Update dependency vite to v8":                                 {"vite", "v8"},
		"Update Helm release prometheus-blackbox-exporter to v11.21.3": {"prometheus-blackbox-exporter", "v11.21.3"},
		"Update docker/login-action action to v4.8.0":                  {"docker/login-action", "v4.8.0"},
		"Update dependency ubuntu to v26":                              {"ubuntu", "v26"},
	}
	for title, want := range cases {
		c, l, ok := parseRenovateTitle(title)
		if !ok || c != want[0] || l != want[1] {
			t.Errorf("%q -> %q %q %v", title, c, l, ok)
		}
	}
	if _, _, ok := parseRenovateTitle("Configure Renovate"); ok {
		t.Error("onboarding PR parsed")
	}
	if m := median([]time.Duration{3, 1, 2, 10}); m != 2 {
		t.Errorf("median = %v", m)
	}
}
