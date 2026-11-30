package main

// The weekly alert audit ( alert-diagnostics audit, a CronJob ): how did
// the alerts of the last 7 days behave? From Prometheus' ALERTS series,
// each firing alert's runs: how often, how long, and how many were over
// within 10 minutes, before anyone could have done anything. From this
// service's own counter, how many messages reached the phone. Sent to ntfy
// as one quiet message.
//
// Whether an alert needed action, nothing here can know. What it can show
// is the alert that keeps ringing and stops by itself: a longer for:, a
// different threshold, or not an alert at all.

import (
	"context"
	"fmt"
	"math"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	auditWindow = 7 * 24 * time.Hour
	auditStep   = time.Minute
	// A run this short ended before a person could have reacted.
	auditShort = 10 * time.Minute
)

// Alerts that only ring on the phone; the others are routed to "null",
// RunGuard or the quiet release message ( kube-prometheus-stack-values.yaml ).
const auditQuery = `ALERTS{alertstate="firing",severity=~"critical|warning"}`

type alertStats struct {
	name     string
	severity string
	runs     int
	short    int
	total    time.Duration
	longest  time.Duration
	ongoing  bool
	messages int
}

// runs cuts one series' samples ( unix seconds, one per step while
// firing ) into runs: a gap longer than a step ends one.
func runs(ts []int64, step time.Duration) []time.Duration {
	var out []time.Duration
	s := int64(step / time.Second)
	for i := 0; i < len(ts); {
		j := i
		for j+1 < len(ts) && ts[j+1]-ts[j] <= s {
			j++
		}
		out = append(out, time.Duration(ts[j]-ts[i]+s)*time.Second)
		i = j + 1
	}
	return out
}

type rangeSeries struct {
	Metric map[string]string `json:"metric"`
	Values [][2]any          `json:"values"`
}

// collect folds every series into per-alert stats. A run still going at
// the end of the window counts, with the time so far, but not as short.
func collect(series []rangeSeries, end time.Time, step time.Duration) map[string]*alertStats {
	stats := map[string]*alertStats{}
	for _, s := range series {
		name := s.Metric["alertname"]
		st := stats[name]
		if st == nil {
			st = &alertStats{name: name, severity: s.Metric["severity"]}
			stats[name] = st
		}
		if s.Metric["severity"] == "critical" {
			st.severity = "critical"
		}
		var ts []int64
		for _, v := range s.Values {
			if f, ok := v[0].(float64); ok {
				ts = append(ts, int64(f))
			}
		}
		rs := runs(ts, step)
		for i, d := range rs {
			st.runs++
			st.total += d
			if d > st.longest {
				st.longest = d
			}
			last := i == len(rs)-1 && end.Unix()-ts[len(ts)-1] <= int64(step/time.Second)
			if last {
				st.ongoing = true
			} else if d < auditShort {
				st.short++
			}
		}
	}
	return stats
}

func dur(d time.Duration) string {
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%.0fh", math.Round(d.Hours()))
	default:
		return fmt.Sprintf("%.0fd", math.Round(d.Hours()/24))
	}
}

// auditReport is the ntfy message. counted: whether the phone counter
// covers the whole week ( it starts when this service does ).
func auditReport(stats map[string]*alertStats, counted bool) string {
	var all []*alertStats
	runsTotal, shortTotal, messages, crit := 0, 0, 0, 0
	for _, s := range stats {
		all = append(all, s)
		runsTotal += s.runs
		shortTotal += s.short
		messages += s.messages
		if s.severity == "critical" {
			crit += s.messages
		}
	}
	var b strings.Builder
	if len(all) == 0 {
		return "No warning or critical alert fired in the last 7 days."
	}
	fmt.Fprintf(&b, "%d alerts fired %d times; %d of those were over within %d minutes.\n",
		len(all), runsTotal, shortTotal, int(auditShort.Minutes()))
	if counted {
		fmt.Fprintf(&b, "Messages to the phone: %d ( %d critical ).\n", messages, crit)
	} else {
		fmt.Fprintf(&b, "Messages to the phone so far: %d ( %d critical ), counted since this started, not the whole week.\n", messages, crit)
	}

	// Noisy: rings again and again and stops by itself.
	var noisy []*alertStats
	for _, s := range all {
		if s.runs >= 3 && s.short*2 >= s.runs {
			noisy = append(noisy, s)
		}
	}
	sort.Slice(noisy, func(i, j int) bool {
		if noisy[i].short != noisy[j].short {
			return noisy[i].short > noisy[j].short
		}
		return noisy[i].name < noisy[j].name
	})
	if len(noisy) > 0 {
		b.WriteString("\nNoise ( stopped by itself, a longer for: or no alert ):\n")
		for _, s := range noisy {
			fmt.Fprintf(&b, "- %s: %d times, %d short\n", s.name, s.runs, s.short)
		}
	}

	// Ignored: on for a day or more, so it has stopped meaning anything.
	var stuck []*alertStats
	for _, s := range all {
		if s.longest >= 24*time.Hour {
			stuck = append(stuck, s)
		}
	}
	sort.Slice(stuck, func(i, j int) bool { return stuck[i].longest > stuck[j].longest })
	if len(stuck) > 0 {
		b.WriteString("\nOn for a day or more ( fix it, or it trains me to ignore it ):\n")
		for _, s := range stuck {
			now := ""
			if s.ongoing {
				now = ", still firing"
			}
			fmt.Fprintf(&b, "- %s: %s%s\n", s.name, dur(s.longest), now)
		}
	}

	sort.Slice(all, func(i, j int) bool {
		if all[i].runs != all[j].runs {
			return all[i].runs > all[j].runs
		}
		return all[i].name < all[j].name
	})
	b.WriteString("\nAll, most often first ( times, short, longest, phone ):\n")
	for _, s := range all {
		sev := ""
		if s.severity == "critical" {
			sev = " ( critical )"
		}
		fmt.Fprintf(&b, "- %s%s: %d, %d, %s, %d\n", s.name, sev, s.runs, s.short, dur(s.longest), s.messages)
	}
	return strings.TrimRight(b.String(), "\n")
}

func (s *server) audit(ctx context.Context, now time.Time) (string, error) {
	var resp struct {
		Data struct {
			Result []rangeSeries `json:"result"`
		} `json:"data"`
	}
	q := url.Values{
		"query": {auditQuery},
		"start": {strconv.FormatInt(now.Add(-auditWindow).Unix(), 10)},
		"end":   {strconv.FormatInt(now.Unix(), 10)},
		"step":  {strconv.Itoa(int(auditStep.Seconds()))},
	}
	if err := s.prom.get(ctx, "/api/v1/query_range", q, &resp); err != nil {
		return "", err
	}
	stats := collect(resp.Data.Result, now, auditStep)

	// Messages that reached the phone, from this service's own counter.
	var sent struct {
		Data struct {
			Result []struct {
				Metric map[string]string `json:"metric"`
				Value  [2]any            `json:"value"`
			} `json:"result"`
		} `json:"data"`
	}
	counted := false
	if err := s.prom.get(ctx, "/api/v1/query", url.Values{"query": {
		`sum by (alertname) (increase(alert_diagnostics_notifications_total{status="firing"}[7d]))`,
	}}, &sent); err == nil {
		for _, r := range sent.Data.Result {
			str, _ := r.Value[1].(string)
			v, err := strconv.ParseFloat(str, 64)
			if st := stats[r.Metric["alertname"]]; st != nil && err == nil {
				st.messages = int(math.Round(v))
			}
		}
	}
	var oldest struct {
		Data struct {
			Result []struct {
				Value [2]any `json:"value"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := s.prom.get(ctx, "/api/v1/query", url.Values{"query": {
		`min(min_over_time(timestamp(alert_diagnostics_up)[7d:1h]))`,
	}}, &oldest); err == nil && len(oldest.Data.Result) > 0 {
		str, _ := oldest.Data.Result[0].Value[1].(string)
		if v, err := strconv.ParseFloat(str, 64); err == nil {
			counted = now.Unix()-int64(v) >= int64(auditWindow/time.Second)-3600
		}
	}
	return auditReport(stats, counted) + "\n\n" + s.handReport(ctx), nil
}
