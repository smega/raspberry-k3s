package main

// The incident timeline that writes itself ( alert-diagnostics timeline,
// a CronJob ): once a critical alert has been over for 15 minutes, a
// postmortem draft with everything the cluster recorded around it, from
// two hours before to half an hour after:
//
//	alerts      what fired and resolved, any severity that pages
//	nodes       cordons, NotReady
//	visitors    what the status checker saw down, and for how long
//	changes     rollouts ( new ReplicaSets ), commits to the repo
//	pods        restarts
//
// All from Prometheus and the GitHub API, not Kubernetes events: those
// are gone after an hour. The draft goes to the private repo
// ( DRAFTS_REPO, see publish ), because it has exact times and the public
// postmortems don't: a human cuts it down and moves it. Without
// DRAFTS_REPO it only prints the draft.

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	incidentLookback = 48 * time.Hour
	// A critical alert has to stay resolved this long before its draft is
	// written: it might come back, and that's the same incident.
	incidentSettle = 15 * time.Minute
	incidentBefore = 2 * time.Hour
	incidentAfter  = 30 * time.Minute
	timelineStep   = time.Minute
	commitsRepo    = "smega/raspberry-k3s"
)

type run struct {
	labels  map[string]string
	start   time.Time
	end     time.Time
	ongoing bool
}

// rangeRuns: each series' runs of samples ( a series is present while
// the expression holds ) between from and to.
func (s *server) rangeRuns(ctx context.Context, query string, from, to time.Time, step time.Duration) ([]run, error) {
	var resp struct {
		Data struct {
			Result []rangeSeries `json:"result"`
		} `json:"data"`
	}
	q := url.Values{
		"query": {query},
		"start": {strconv.FormatInt(from.Unix(), 10)},
		"end":   {strconv.FormatInt(to.Unix(), 10)},
		"step":  {strconv.Itoa(int(step.Seconds()))},
	}
	if err := s.prom.get(ctx, "/api/v1/query_range", q, &resp); err != nil {
		return nil, err
	}
	return seriesRuns(resp.Data.Result, to, step), nil
}

func seriesRuns(series []rangeSeries, to time.Time, step time.Duration) []run {
	var out []run
	st := int64(step / time.Second)
	for _, sr := range series {
		var ts []int64
		for _, v := range sr.Values {
			if f, ok := v[0].(float64); ok {
				ts = append(ts, int64(f))
			}
		}
		for i := 0; i < len(ts); {
			j := i
			for j+1 < len(ts) && ts[j+1]-ts[j] <= st {
				j++
			}
			out = append(out, run{
				labels:  sr.Metric,
				start:   time.Unix(ts[i], 0).UTC(),
				end:     time.Unix(ts[j]+st, 0).UTC(),
				ongoing: to.Unix()-ts[j] <= st,
			})
			i = j + 1
		}
	}
	return out
}

type incident struct {
	start, end time.Time
	alerts     []string
}

// mergeIncidents: overlapping critical runs ( or ones within the settle
// time of each other ) are one incident. Only finished ones: none of its
// alerts still firing, the last one over for incidentSettle.
func mergeIncidents(runs []run, now time.Time) []incident {
	sort.Slice(runs, func(i, j int) bool { return runs[i].start.Before(runs[j].start) })
	var out []incident
	var open []bool
	for _, r := range runs {
		name := r.labels["alertname"]
		n := len(out)
		if n > 0 && !r.start.After(out[n-1].end.Add(incidentSettle)) {
			if r.end.After(out[n-1].end) {
				out[n-1].end = r.end
			}
			if !contains(out[n-1].alerts, name) {
				out[n-1].alerts = append(out[n-1].alerts, name)
			}
			open[n-1] = open[n-1] || r.ongoing
			continue
		}
		out = append(out, incident{start: r.start, end: r.end, alerts: []string{name}})
		open = append(open, r.ongoing)
	}
	var done []incident
	for i, in := range out {
		if !open[i] && now.Sub(in.end) >= incidentSettle {
			done = append(done, in)
		}
	}
	return done
}

// An event's key says what happened ( "Alert fired: TargetDown" ), its
// detail where; events with the same key within compactWithin become one
// line with all the places.
type event struct {
	at     time.Time
	key    string
	detail string
}

const compactWithin = 5 * time.Minute

func compact(ev []event) []string {
	sort.SliceStable(ev, func(i, j int) bool { return ev[i].at.Before(ev[j].at) })
	used := make([]bool, len(ev))
	var out []string
	for i, e := range ev {
		if used[i] {
			continue
		}
		var details []string
		if e.detail != "" {
			details = append(details, e.detail)
		}
		for j := i + 1; j < len(ev) && ev[j].at.Sub(e.at) <= compactWithin; j++ {
			if !used[j] && ev[j].key == e.key {
				used[j] = true
				if ev[j].detail != "" && !contains(details, ev[j].detail) {
					details = append(details, ev[j].detail)
				}
			}
		}
		line := e.at.UTC().Format("01-02 15:04") + "\t" + e.key
		if len(details) > 0 {
			line += " ( " + strings.Join(details, "; ") + " )"
		}
		out = append(out, line)
	}
	return out
}

func where(l map[string]string) string {
	var parts []string
	for _, k := range []string{"namespace", "node", "service", "pod", "deployment", "job_name", "instance"} {
		if v := l[k]; v != "" {
			parts = append(parts, v)
			if len(parts) == 2 {
				break
			}
		}
	}
	return strings.Join(parts, ", ")
}

func minutes(d time.Duration) string {
	if d < time.Hour {
		return fmt.Sprintf("%d min", int(d.Round(time.Minute).Minutes()))
	}
	return fmt.Sprintf("%dh %02dm", int(d.Hours()), int(d.Minutes())%60)
}

func (s *server) timelineEvents(ctx context.Context, from, to time.Time) ([]event, []string) {
	var ev []event
	var notes []string
	add := func(what string, err error) {
		if err != nil {
			notes = append(notes, fmt.Sprintf("%s: could not read ( %v )", what, err))
		}
	}

	rs, err := s.rangeRuns(ctx, `ALERTS{alertstate="firing",severity=~"critical|warning"}`, from, to, timelineStep)
	add("alerts", err)
	for _, r := range rs {
		name := r.labels["alertname"]
		if r.labels["severity"] == "critical" {
			name = "**" + name + "** ( critical )"
		}
		if r.start.After(from) {
			ev = append(ev, event{r.start, "Alert fired: " + name, where(r.labels)})
		}
		if !r.ongoing {
			d := where(r.labels)
			if d != "" {
				d += ", "
			}
			ev = append(ev, event{r.end, "Resolved: " + name, d + "after " + minutes(r.end.Sub(r.start))})
		}
	}

	rs, err = s.rangeRuns(ctx, `max by (node) (kube_node_spec_unschedulable) == 1`, from, to, timelineStep)
	add("cordons", err)
	for _, r := range rs {
		if r.start.After(from) {
			ev = append(ev, event{r.start, "Node cordoned", r.labels["node"]})
		}
		if !r.ongoing {
			ev = append(ev, event{r.end, "Node uncordoned", r.labels["node"]})
		}
	}

	rs, err = s.rangeRuns(ctx, `max by (node) (kube_node_status_condition{condition="Ready",status="true"}) == 0`, from, to, timelineStep)
	add("node readiness", err)
	for _, r := range rs {
		ev = append(ev, event{r.start, "Node NotReady", r.labels["node"]})
		if !r.ongoing {
			ev = append(ev, event{r.end, "Node Ready again", r.labels["node"] + " after " + minutes(r.end.Sub(r.start))})
		}
	}

	rs, err = s.rangeRuns(ctx, `max by (service) (status_service_up) == 0`, from, to, timelineStep)
	add("status checker", err)
	for _, r := range rs {
		ev = append(ev, event{r.start, "Status checker: down", r.labels["service"]})
		if !r.ongoing {
			ev = append(ev, event{r.end, "Status checker: up again", r.labels["service"] + " after " + minutes(r.end.Sub(r.start))})
		}
	}

	rs, err = s.rangeRuns(ctx, `sum by (namespace, pod) (increase(kube_pod_container_status_restarts_total[5m])) >= 1`, from, to, 5*time.Minute)
	add("restarts", err)
	for _, r := range rs {
		ev = append(ev, event{r.start, "Pods restarting", r.labels["namespace"] + "/" + r.labels["pod"]})
	}

	// A rollout is a new ReplicaSet; its value is its creation time.
	var rsets struct {
		Data struct {
			Result []struct {
				Metric map[string]string `json:"metric"`
				Value  [2]any            `json:"value"`
			} `json:"result"`
		} `json:"data"`
	}
	window := strconv.Itoa(int(to.Sub(from).Seconds())) + "s"
	q := url.Values{
		"query": {`max by (namespace, owner_name) (max_over_time(kube_replicaset_created[` + window + `]) * on (namespace, replicaset) group_left (owner_name) max by (namespace, replicaset, owner_name) (max_over_time(kube_replicaset_owner{owner_kind="Deployment"}[` + window + `])))`},
		"time":  {strconv.FormatInt(to.Unix(), 10)},
	}
	if err := s.prom.get(ctx, "/api/v1/query", q, &rsets); err != nil {
		add("rollouts", err)
	}
	for _, r := range rsets.Data.Result {
		str, _ := r.Value[1].(string)
		v, err := strconv.ParseFloat(str, 64)
		if err != nil {
			continue
		}
		at := time.Unix(int64(v), 0).UTC()
		if at.After(from) && at.Before(to) {
			ev = append(ev, event{at, "Rollout", r.Metric["namespace"] + "/" + r.Metric["owner_name"]})
		}
	}

	commits, err := s.commits(ctx, from, to)
	add("commits", err)
	ev = append(ev, commits...)

	return ev, notes
}

// commits to the public repo in the window ( unauthenticated: 60 calls an
// hour is plenty for one call per incident ).
func (s *server) commits(ctx context.Context, from, to time.Time) ([]event, error) {
	u := fmt.Sprintf("https://api.github.com/repos/%s/commits?since=%s&until=%s&per_page=50",
		commitsRepo, from.Format(time.RFC3339), to.Format(time.RFC3339))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := s.web.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub: HTTP %d", resp.StatusCode)
	}
	var list []struct {
		SHA    string `json:"sha"`
		Commit struct {
			Message   string `json:"message"`
			Committer struct {
				Date time.Time `json:"date"`
			} `json:"committer"`
		} `json:"commit"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		return nil, err
	}
	var out []event
	for _, c := range list {
		msg, _, _ := strings.Cut(c.Commit.Message, "\n")
		out = append(out, event{c.Commit.Committer.Date.UTC(), fmt.Sprintf("Commit %s: %s", c.SHA[:7], oneLine(msg, 100)), ""})
	}
	return out, nil
}

func draftName(in incident) string {
	return fmt.Sprintf("%s-%s.md", in.start.UTC().Format("2006-01-02-1504"), strings.ToLower(in.alerts[0]))
}

func draft(in incident, ev []event, notes []string, now time.Time) string {
	var b strings.Builder
	day := in.start.UTC().Format("2006-01-02")
	fmt.Fprintf(&b, "# %s: %s ( draft )\n\n", day, strings.Join(in.alerts, ", "))
	b.WriteString("> Written by alert-diagnostics from Prometheus and GitHub on " + now.UTC().Format("2006-01-02 15:04") +
		" UTC, not reviewed. Times are UTC. Before any of it goes public: the summary, the cause and the actions are\n" +
		"> mine to write, and clock times of my own work on a weekday become relative times.\n\n")
	b.WriteString("| | |\n|---|---|\n")
	fmt.Fprintf(&b, "| Critical alerts | %s |\n", strings.Join(in.alerts, ", "))
	fmt.Fprintf(&b, "| From first to last | %s to %s ( %s ) |\n", in.start.UTC().Format("2006-01-02 15:04"), in.end.UTC().Format("15:04"), minutes(in.end.Sub(in.start)))
	var down []string
	for _, e := range ev {
		if e.key == "Status checker: up again" {
			down = append(down, "down: "+e.detail)
		}
	}
	if len(down) == 0 {
		b.WriteString("| Status checker | nothing down |\n")
	} else {
		fmt.Fprintf(&b, "| Status checker | %s |\n", strings.Join(down, "; "))
	}
	b.WriteString("| Impact on visitors | ? |\n| Detected by | ? |\n| Status | ? |\n\n")
	b.WriteString("## Summary\n\n?\n\n## Timeline\n\n")
	fmt.Fprintf(&b, "From %s before the first critical alert to %s after the last.\n\n",
		minutes(incidentBefore), minutes(incidentAfter))
	b.WriteString("| Time | Event |\n|---|---|\n")
	for _, line := range compact(ev) {
		at, text, _ := strings.Cut(line, "\t")
		t, _ := time.Parse("01-02 15:04", at)
		t = time.Date(in.start.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), 0, 0, time.UTC)
		if !t.Before(in.start.Truncate(time.Minute)) && !t.After(in.end) {
			at = "**" + at + "**"
		}
		fmt.Fprintf(&b, "| %s | %s |\n", at, strings.ReplaceAll(text, "|", "/"))
	}
	if len(notes) > 0 {
		b.WriteString("\nMissing from this draft:\n\n")
		for _, n := range notes {
			b.WriteString("- " + n + "\n")
		}
	}
	b.WriteString("\n## Cause\n\n?\n\n## What went well\n\n?\n\n## What went wrong\n\n?\n\n## Actions\n\n?\n")
	return b.String()
}

// timelines writes a draft for every finished incident of the last two
// days that has none yet.
func (s *server) timelines(ctx context.Context, now time.Time) error {
	rs, err := s.rangeRuns(ctx, `ALERTS{alertstate="firing",severity="critical"}`, now.Add(-incidentLookback), now, timelineStep)
	if err != nil {
		return err
	}
	incidents := mergeIncidents(rs, now)
	if len(incidents) == 0 {
		fmt.Println("no finished incident in the last 48 hours")
		return nil
	}
	repo := os.Getenv("DRAFTS_REPO")
	dir := ""
	if repo != "" {
		if dir, err = cloneDrafts(ctx, repo); err != nil {
			return err
		}
	}
	for _, in := range incidents {
		name := draftName(in)
		if dir != "" {
			if _, err := os.Stat(filepath.Join(dir, draftsDir, name)); err == nil {
				continue
			}
		}
		ev, notes := s.timelineEvents(ctx, in.start.Add(-incidentBefore), in.end.Add(incidentAfter))
		md := draft(in, ev, notes, now)
		if dir == "" {
			fmt.Printf("=== %s\n%s\n", name, md)
			continue
		}
		if err := pushDraft(ctx, dir, name, md); err != nil {
			return err
		}
		fmt.Printf("draft %s pushed ( %d events )\n", name, len(ev))
	}
	return nil
}

// The private repo, over ssh with its own deploy key ( write, that repo
// only ), mounted at /etc/drafts-key.
const draftsDir = "postmortem-drafts"

func git(ctx context.Context, dir string, args ...string) error {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"HOME=/tmp",
		"GIT_SSH_COMMAND=ssh -i "+keyCopy+" -o UserKnownHostsFile=/etc/drafts-key/known_hosts -o StrictHostKeyChecking=yes",
		"GIT_AUTHOR_NAME=alert-diagnostics", "GIT_AUTHOR_EMAIL=alert-diagnostics@smega.eu",
		"GIT_COMMITTER_NAME=alert-diagnostics", "GIT_COMMITTER_EMAIL=alert-diagnostics@smega.eu")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("git %s: %v: %s", args[0], err, oneLine(string(out), 300))
	}
	return nil
}

// The Secret is mounted group-readable ( fsGroup ), and ssh refuses a key
// anyone but its owner can read: a private copy, 0600, for the run.
var keyCopy = filepath.Join(os.TempDir(), "drafts-identity")

func cloneDrafts(ctx context.Context, repo string) (string, error) {
	key, err := os.ReadFile("/etc/drafts-key/identity")
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(keyCopy, key, 0o600); err != nil {
		return "", err
	}
	// A few tries: on 2026-11-29 the 04:00 run failed on "Could not
	// resolve hostname github.com" ( the upstream DNS blip some nights at
	// that time, monitoring/dns-probe.yaml ) and KubeJobFailed fired.
	for try := 1; ; try++ {
		dir, err := os.MkdirTemp("", "drafts")
		if err != nil {
			return "", err
		}
		err = git(ctx, dir, "clone", "-q", "--depth", "1", repo, ".")
		if err == nil || try == cloneTries {
			return dir, err
		}
		log.Printf("timeline: clone try %d: %v", try, err)
		os.RemoveAll(dir)
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(30 * time.Second):
		}
	}
}

const cloneTries = 4

func pushDraft(ctx context.Context, dir, name, md string) error {
	if err := os.MkdirAll(filepath.Join(dir, draftsDir), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, draftsDir, name), []byte(md), 0o644); err != nil {
		return err
	}
	if err := git(ctx, dir, "add", filepath.Join(draftsDir, name)); err != nil {
		return err
	}
	if err := git(ctx, dir, "commit", "-q", "-m", "postmortem draft: "+strings.TrimSuffix(name, ".md")); err != nil {
		return err
	}
	return git(ctx, dir, "push", "-q", "origin", "HEAD")
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
