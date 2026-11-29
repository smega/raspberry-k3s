package main

// How out of date is the cluster, in days? Every 6 hours, from public APIs:
//
//	renovate   each open Renovate pull request is an update not yet
//	           running: how many days it has waited
//	k3s        the nodes' version against k3s's stable channel, and how
//	           long the newer one has been out
//	lead time  how long Renovate's merged pull requests of the last 30
//	           days waited, the median
//
// Exposed on /metrics with the notification counter ( metrics.go );
// Prometheus alerts on an update that waits over 30 days
// ( monitoring/alert-diagnostics.yaml ) and status-api shows the list.
// Chart and image updates come in through Renovate, so its pull requests
// are the list of what's behind; minor and patch ones merge by themselves.

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	driftRepo     = "smega/raspberry-k3s"
	driftEvery    = 6 * time.Hour
	k3sChannelURL = "https://update.k3s.io/v1-release/channels"
)

type driftItem struct {
	Component string
	Current   string
	Latest    string
	Source    string // renovate | k3s
	Since     time.Time
}

type driftState struct {
	mu        sync.Mutex
	items     []driftItem
	leadTime  time.Duration // median, merged Renovate PRs, 30 days
	leadCount int
	checkedAt time.Time
	ok        bool
}

// "Update dependency vite to v8", "Update Helm release x to v1.2.3",
// "Update docker/login-action action to v4.8.0".
var renovateTitle = regexp.MustCompile(`^Update (?:dependency |Helm release |module )?(.+?)(?: action| digest)? to (\S+)`)

func parseRenovateTitle(title string) (component, latest string, ok bool) {
	m := renovateTitle.FindStringSubmatch(title)
	if m == nil {
		return "", "", false
	}
	return m[1], m[2], true
}

func median(ds []time.Duration) time.Duration {
	if len(ds) == 0 {
		return 0
	}
	s := append([]time.Duration(nil), ds...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	if len(s)%2 == 1 {
		return s[len(s)/2]
	}
	return (s[len(s)/2-1] + s[len(s)/2]) / 2
}

func (s *server) getJSON(ctx context.Context, url string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := s.web.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: HTTP %d", url, resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

type pull struct {
	Title     string     `json:"title"`
	CreatedAt time.Time  `json:"created_at"`
	MergedAt  *time.Time `json:"merged_at"`
	User      struct {
		Login string `json:"login"`
	} `json:"user"`
}

func isRenovate(p pull) bool { return strings.HasPrefix(p.User.Login, "renovate") }

func (s *server) checkDrift(ctx context.Context, now time.Time) error {
	var items []driftItem

	var open []pull
	if err := s.getJSON(ctx, "https://api.github.com/repos/"+driftRepo+"/pulls?state=open&per_page=100", &open); err != nil {
		return err
	}
	for _, p := range open {
		if !isRenovate(p) {
			continue
		}
		if c, latest, ok := parseRenovateTitle(p.Title); ok {
			items = append(items, driftItem{Component: c, Latest: latest, Source: "renovate", Since: p.CreatedAt})
		}
	}

	var closed []pull
	if err := s.getJSON(ctx, "https://api.github.com/repos/"+driftRepo+"/pulls?state=closed&per_page=100&sort=updated&direction=desc", &closed); err != nil {
		return err
	}
	var waits []time.Duration
	for _, p := range closed {
		if isRenovate(p) && p.MergedAt != nil && now.Sub(*p.MergedAt) <= 30*24*time.Hour {
			waits = append(waits, p.MergedAt.Sub(p.CreatedAt))
		}
	}

	// k3s: the stable channel's version against the nodes'.
	var channels struct {
		Data []struct {
			Name   string `json:"name"`
			Latest string `json:"latest"`
		} `json:"data"`
	}
	if err := s.getJSON(ctx, k3sChannelURL, &channels); err != nil {
		return err
	}
	stable := ""
	for _, c := range channels.Data {
		if c.Name == "stable" {
			stable = c.Latest
		}
	}
	var nodes struct {
		Items []struct {
			Status struct {
				NodeInfo struct {
					KubeletVersion string `json:"kubeletVersion"`
				} `json:"nodeInfo"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := s.kube.get(ctx, "/api/v1/nodes", nil, &nodes); err != nil {
		return err
	}
	// The oldest node's version is what the cluster runs.
	current := ""
	for _, n := range nodes.Items {
		v := n.Status.NodeInfo.KubeletVersion
		if current == "" || v < current {
			current = v
		}
	}
	if stable != "" && current != "" && current != stable {
		var rel struct {
			PublishedAt time.Time `json:"published_at"`
		}
		since := now
		if err := s.getJSON(ctx, "https://api.github.com/repos/k3s-io/k3s/releases/tags/"+stable, &rel); err == nil {
			since = rel.PublishedAt
		}
		items = append(items, driftItem{Component: "k3s", Current: current, Latest: stable, Source: "k3s", Since: since})
	}

	sort.Slice(items, func(i, j int) bool { return items[i].Since.Before(items[j].Since) })
	s.drift.mu.Lock()
	s.drift.items, s.drift.leadTime, s.drift.leadCount = items, median(waits), len(waits)
	s.drift.checkedAt, s.drift.ok = now, true
	s.drift.mu.Unlock()
	return nil
}

func (s *server) driftLoop() {
	for {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		if err := s.checkDrift(ctx, time.Now()); err != nil {
			log.Printf("drift: %v", err)
			s.drift.mu.Lock()
			s.drift.ok = false
			s.drift.mu.Unlock()
		}
		cancel()
		time.Sleep(driftEvery)
	}
}

// driftMetrics: appended to /metrics.
func (s *server) driftMetrics(b *strings.Builder, now time.Time) {
	s.drift.mu.Lock()
	defer s.drift.mu.Unlock()
	if s.drift.checkedAt.IsZero() {
		return
	}
	b.WriteString("# HELP version_drift_days How long a newer version has been waiting to run here, in days.\n")
	b.WriteString("# TYPE version_drift_days gauge\n")
	for _, it := range s.drift.items {
		fmt.Fprintf(b, "version_drift_days{component=\"%s\",current=\"%s\",latest=\"%s\",source=\"%s\"} %.2f\n",
			escapeLabel(it.Component), escapeLabel(it.Current), escapeLabel(it.Latest), it.Source, now.Sub(it.Since).Hours()/24)
	}
	b.WriteString("# HELP version_drift_updates_waiting Updates not running yet.\n")
	b.WriteString("# TYPE version_drift_updates_waiting gauge\n")
	fmt.Fprintf(b, "version_drift_updates_waiting %d\n", len(s.drift.items))
	b.WriteString("# HELP version_drift_lead_time_days Median wait of Renovate's merged pull requests, last 30 days.\n")
	b.WriteString("# TYPE version_drift_lead_time_days gauge\n")
	fmt.Fprintf(b, "version_drift_lead_time_days %.2f\n", s.drift.leadTime.Hours()/24)
	b.WriteString("# TYPE version_drift_lead_time_count gauge\n")
	fmt.Fprintf(b, "version_drift_lead_time_count %d\n", s.drift.leadCount)
	b.WriteString("# HELP version_drift_check_success 1 if the last check could read everything.\n")
	b.WriteString("# TYPE version_drift_check_success gauge\n")
	ok := 0
	if s.drift.ok {
		ok = 1
	}
	fmt.Fprintf(b, "version_drift_check_success %d\n", ok)
	fmt.Fprintf(b, "version_drift_check_timestamp_seconds %d\n", s.drift.checkedAt.Unix())
}
