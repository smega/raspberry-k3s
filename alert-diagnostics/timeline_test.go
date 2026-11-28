package main

import (
	"strings"
	"testing"
	"time"
)

func TestMergeIncidents(t *testing.T) {
	at := func(h, m int) time.Time { return time.Date(2026, 11, 26, h, m, 0, 0, time.UTC) }
	r := func(name string, s, e time.Time, ongoing bool) run {
		return run{labels: map[string]string{"alertname": name}, start: s, end: e, ongoing: ongoing}
	}
	runs := []run{
		r("StatusSLOFastBurn", at(10, 0), at(10, 30), false),
		// 10 minutes after: the same incident
		r("TrafficErrorsFastBurn", at(10, 40), at(11, 0), false),
		// hours later, still firing: not finished
		r("StatusCheckerStale", at(15, 0), at(15, 20), true),
	}
	got := mergeIncidents(runs, at(15, 20))
	if len(got) != 1 || !got[0].start.Equal(at(10, 0)) || !got[0].end.Equal(at(11, 0)) ||
		strings.Join(got[0].alerts, ",") != "StatusSLOFastBurn,TrafficErrorsFastBurn" {
		t.Fatalf("got %+v", got)
	}
	// just resolved: wait for the settle time
	if n := len(mergeIncidents(runs[:2], at(11, 10))); n != 0 {
		t.Errorf("%d incidents 10 minutes after the end, want 0", n)
	}
}

func TestSeriesRuns(t *testing.T) {
	sr := []rangeSeries{series("X", "critical", 0, 60, 120, 600)}
	got := seriesRuns(sr, time.Unix(600, 0), time.Minute)
	if len(got) != 2 || got[0].end.Unix() != 180 || got[0].ongoing || !got[1].ongoing {
		t.Fatalf("got %+v", got)
	}
}

func TestDraft(t *testing.T) {
	in := incident{start: time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC), end: time.Date(2026, 11, 26, 10, 45, 0, 0, time.UTC), alerts: []string{"StatusSLOFastBurn"}}
	ev := []event{
		{time.Date(2026, 11, 26, 9, 10, 0, 0, time.UTC), "Commit abc1234: a | b", ""},
		{time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC), "Alert fired: TargetDown", "kong"},
		{time.Date(2026, 11, 26, 10, 2, 0, 0, time.UTC), "Alert fired: TargetDown", "monitoring"},
		{time.Date(2026, 11, 26, 10, 50, 0, 0, time.UTC), "Status checker: up again", "Personal site after 50 min"},
	}
	md := draft(in, ev, []string{"restarts: could not read ( x )"}, in.end)
	for _, want := range []string{
		"# 2026-11-26: StatusSLOFastBurn ( draft )",
		"| From first to last | 2026-11-26 10:00 to 10:45 ( 45 min ) |",
		"| Status checker | down: Personal site after 50 min |",
		"| 11-26 09:10 | Commit abc1234: a / b |",
		"| **11-26 10:00** | Alert fired: TargetDown ( kong; monitoring ) |",
		"- restarts: could not read ( x )",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("draft lacks %q:\n%s", want, md)
		}
	}
	if draftName(in) != "2026-11-26-1000-statusslofastburn.md" {
		t.Errorf("draftName = %s", draftName(in))
	}
}
