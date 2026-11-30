package main

// What people do to the cluster by hand, as a counter: the toil that
// GitOps is meant to remove. kube-master's API server logs every request
// of the admin certificate and the phone's changes ( infra repo
// projects/raspberry-k3s/k3s-config/audit-policy.yaml ), audit-log-tail
// puts that into Loki, and this counts it in 5-minute windows that follow
// each other exactly, so nothing is counted twice or skipped while the
// service runs. Loki keeps 3 days, too short for a weekly figure;
// Prometheus keeps the counter for 30.
//
// Not a Loki recording rule: that needs Prometheus's remote-write
// receiver, and the apps that may query Prometheus could then write to it.

import (
	"context"
	"fmt"
	"log"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	handWindow = 5 * time.Minute
	// Lines reach Loki a few seconds late: a window is read this long
	// after it closes.
	handLag = time.Minute
	// After a gap ( Loki down, a restart ), windows older than this are
	// given up rather than caught up.
	handCatchUp = 6 * time.Hour
	// A new series shows 0 this long before its count: Prometheus's
	// increase() can't see a series' first value, so without it every
	// restart ( every new image ) would drop the first window of each
	// key. Two scrapes at the PodMonitor's 1m.
	handHold = 150 * time.Second
)

const handQuery = `sum by (verb, objectRef_resource, user_username) (count_over_time(` +
	`{namespace="kube-system", app="audit-log-tail"} | json [5m]))`

type handKey struct{ verb, resource, user string }

type handState struct {
	mu      sync.Mutex
	counts  map[handKey]float64 // exported
	pending map[handKey]float64 // counted, held back while the series is new
	born    map[handKey]time.Time
	done    time.Time // end of the last window counted
	ok      bool
}

// add counts v for k at now, held back while k's series is new. Locked.
func (h *handState) add(k handKey, v float64, now time.Time) {
	if h.counts == nil {
		h.counts, h.pending, h.born = map[handKey]float64{}, map[handKey]float64{}, map[handKey]time.Time{}
	}
	if _, seen := h.counts[k]; !seen {
		h.counts[k], h.born[k] = 0, now
	}
	h.pending[k] += v
	h.release(now)
}

// release moves held-back counts of series old enough into counts. Locked.
func (h *handState) release(now time.Time) {
	for k, v := range h.pending {
		if now.Sub(h.born[k]) >= handHold {
			h.counts[k] += v
			delete(h.pending, k)
		}
	}
}

// handWindowAt counts the requests of the window that ends at end.
func (s *server) handWindowAt(ctx context.Context, end time.Time) (map[handKey]float64, error) {
	var resp struct {
		Data struct {
			Result []struct {
				Metric map[string]string `json:"metric"`
				Value  [2]any            `json:"value"`
			} `json:"result"`
		} `json:"data"`
	}
	q := url.Values{"query": {handQuery}, "time": {strconv.FormatInt(end.UnixNano(), 10)}}
	if err := s.loki.get(ctx, "/loki/api/v1/query", q, &resp); err != nil {
		return nil, err
	}
	out := map[handKey]float64{}
	for _, r := range resp.Data.Result {
		str, _ := r.Value[1].(string)
		v, err := strconv.ParseFloat(str, 64)
		if err != nil {
			continue
		}
		out[handKey{r.Metric["verb"], r.Metric["objectRef_resource"], r.Metric["user_username"]}] += v
	}
	return out, nil
}

// handCount counts every closed window not counted yet.
func (s *server) handCount(ctx context.Context, now time.Time) {
	last := now.Add(-handLag).Truncate(handWindow)
	s.hand.mu.Lock()
	if s.hand.pending != nil {
		s.hand.release(now)
	}
	next := s.hand.done.Add(handWindow)
	if s.hand.done.IsZero() || last.Sub(s.hand.done) > handCatchUp {
		next = last // first run, or a long gap: from the latest window on
	}
	s.hand.mu.Unlock()
	for end := next; !end.After(last); end = end.Add(handWindow) {
		got, err := s.handWindowAt(ctx, end)
		s.hand.mu.Lock()
		if err != nil {
			s.hand.ok = false
			s.hand.mu.Unlock()
			log.Printf("hand changes: %v", err)
			return // this window again next time
		}
		for k, v := range got {
			s.hand.add(k, v, now)
		}
		s.hand.done, s.hand.ok = end, true
		s.hand.mu.Unlock()
	}
}

func (s *server) handLoop() {
	for {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		s.handCount(ctx, time.Now())
		cancel()
		time.Sleep(time.Minute)
	}
}

// handMetrics: appended to /metrics.
func (s *server) handMetrics(b *strings.Builder) {
	s.hand.mu.Lock()
	defer s.hand.mu.Unlock()
	if s.hand.done.IsZero() {
		return
	}
	keys := make([]handKey, 0, len(s.hand.counts))
	for k := range s.hand.counts {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		return fmt.Sprint(keys[i]) < fmt.Sprint(keys[j])
	})
	b.WriteString("# HELP hand_requests_total API requests made by hand ( the admin certificate, the phone ), from the audit log.\n")
	b.WriteString("# TYPE hand_requests_total counter\n")
	for _, k := range keys {
		fmt.Fprintf(b, "hand_requests_total{verb=\"%s\",resource=\"%s\",user=\"%s\"} %.0f\n",
			escapeLabel(k.verb), escapeLabel(k.resource), escapeLabel(k.user), s.hand.counts[k])
	}
	ok := 0
	if s.hand.ok {
		ok = 1
	}
	b.WriteString("# HELP hand_requests_check_success 1 if the last window could be read from Loki.\n")
	b.WriteString("# TYPE hand_requests_check_success gauge\n")
	fmt.Fprintf(b, "hand_requests_check_success %d\n", ok)
	fmt.Fprintf(b, "hand_requests_counted_until_seconds %d\n", s.hand.done.Unix())
}

// handReport: the hand-made part of the weekly alert audit ( audit.go ),
// from Prometheus, which keeps the counter for longer than Loki keeps
// the lines.
func (s *server) handReport(ctx context.Context) string {
	sum := func(q string) map[string]float64 {
		var resp struct {
			Data struct {
				Result []struct {
					Metric map[string]string `json:"metric"`
					Value  [2]any            `json:"value"`
				} `json:"result"`
			} `json:"data"`
		}
		out := map[string]float64{}
		if err := s.prom.get(ctx, "/api/v1/query", url.Values{"query": {q}}, &resp); err != nil {
			return nil
		}
		for _, r := range resp.Data.Result {
			str, _ := r.Value[1].(string)
			if v, err := strconv.ParseFloat(str, 64); err == nil {
				out[r.Metric["resource"]] += v
			}
		}
		return out
	}
	const writes = `verb=~"create|update|patch|delete|deletecollection"`
	changes := sum(`sum by (resource) (increase(hand_requests_total{` + writes + `}[7d]))`)
	if changes == nil {
		return "By hand: not counted ( Prometheus didn't answer )."
	}
	reads := sum(`sum(increase(hand_requests_total{resource="secrets",verb=~"get|list|watch"}[7d]))`)
	phone := sum(`sum(increase(hand_requests_total{user=~"system:serviceaccount:phone-actions:.*",` + writes + `}[7d]))`)
	return formatHand(changes, reads[""], phone[""])
}

func formatHand(changes map[string]float64, secretReads, phone float64) string {
	total := 0.0
	type rc struct {
		r string
		n float64
	}
	var top []rc
	for r, n := range changes {
		if n >= 0.5 {
			total += n
			top = append(top, rc{r, n})
		}
	}
	sort.Slice(top, func(i, j int) bool { return top[i].n > top[j].n || top[i].n == top[j].n && top[i].r < top[j].r })
	var b strings.Builder
	fmt.Fprintf(&b, "By hand, outside Flux: %.0f changes", total)
	if len(top) > 0 {
		parts := []string{}
		for i, t := range top {
			if i == 5 {
				parts = append(parts, "...")
				break
			}
			parts = append(parts, fmt.Sprintf("%s %.0f", t.r, t.n))
		}
		fmt.Fprintf(&b, " ( %s )", strings.Join(parts, ", "))
	}
	fmt.Fprintf(&b, ", %.0f from the phone; %.0f Secret reads.", phone, secretReads)
	return b.String()
}
