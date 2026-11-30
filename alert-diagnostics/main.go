// alert-diagnostics: when an alert fires, collect what I would look at
// first and send it to my phone as a second, quiet ntfy message.
//
// Alertmanager still sends every alert straight to ntfy, as before; this
// service is an extra webhook on the same receivers. If it is down or
// slow, no alert is lost, only its diagnostics.
//
// For each firing alert ( deduplicated for an hour, so repeats don't
// resend it ):
//
//	events      the pod's ( or deployment's, node's, namespace's warning )
//	            Kubernetes events
//	logs        the last lines from Loki: the pod's, or errors in the namespace
//	last change the target's ( or namespace's ) last rollout, the git
//	            revision Flux fetched last, Kustomizations not ready
//	SLO         the status page's error budgets, and what else is firing
//
// Standard library only: the Kubernetes API, Prometheus and Loki are plain
// HTTP. Read-only everywhere ( deployments/alert-diagnostics.yaml ).
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

type alert struct {
	Status      string            `json:"status"`
	Labels      map[string]string `json:"labels"`
	Annotations map[string]string `json:"annotations"`
	StartsAt    time.Time         `json:"startsAt"`
	Fingerprint string            `json:"fingerprint"`
}

type webhook struct {
	Receiver string  `json:"receiver"`
	Alerts   []alert `json:"alerts"`
}

const (
	dedupFor       = time.Hour
	collectTimeout = 25 * time.Second
	sendRetryFor   = 25 * time.Minute
)

type server struct {
	kube *kubeClient
	prom *httpJSON
	loki *httpJSON
	ntfy *ntfyClient
	sent *counter
	web  *http.Client
	// phone-actions' internal address; empty: no buttons.
	phone  string
	drift  driftState
	backup backupState
	hand   handState
	creds  credentialState

	mu   sync.Mutex
	done map[string]time.Time
}

// fresh reports whether this alert's diagnostics haven't been sent within
// dedupFor, and marks them as sent.
func (s *server) fresh(fp string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, t := range s.done {
		if now.Sub(t) > dedupFor {
			delete(s.done, k)
		}
	}
	if _, ok := s.done[fp]; ok {
		return false
	}
	s.done[fp] = now
	return true
}

func (s *server) handle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var hook webhook
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&hook); err != nil {
		http.Error(w, "bad payload", http.StatusBadRequest)
		return
	}
	// Answer Alertmanager at once: collecting takes seconds, and it would
	// retry ( and resend ) on a timeout.
	w.WriteHeader(http.StatusAccepted)
	s.sent.record(hook)
	now := time.Now()
	for _, a := range hook.Alerts {
		if a.Status != "firing" || !s.fresh(a.Fingerprint, now) {
			continue
		}
		go s.diagnose(a)
	}
}

func (s *server) diagnose(a alert) {
	ctx, cancel := context.WithTimeout(context.Background(), collectTimeout)
	defer cancel()
	name := a.Labels["alertname"]
	body := s.report(ctx, a)
	actions := s.actions(ctx, a)
	// Alertmanager already has its 202, so it won't send this again: keep
	// trying while ntfy is away ( game day 2026-11-29: the diagnostics of
	// an alert during an ntfy outage were lost ). Not past the buttons'
	// 30-minute tokens.
	for try, start := 1, time.Now(); ; try++ {
		sctx, scancel := context.WithTimeout(context.Background(), 15*time.Second)
		err := s.ntfy.send(sctx, "Diagnostics: "+name, body, a.Annotations["runbook_url"], actions...)
		scancel()
		if err == nil {
			log.Printf("%s: diagnostics sent ( %d bytes, try %d )", name, len(body), try)
			return
		}
		log.Printf("%s: could not send to ntfy ( try %d ): %v", name, try, err)
		if time.Since(start) > sendRetryFor {
			log.Printf("%s: giving up after %s", name, sendRetryFor)
			return
		}
		time.Sleep(time.Minute)
	}
}

func main() {
	topic, err := ntfyTopic(os.Getenv("NTFY_URL_FILE"))
	if err != nil {
		log.Fatalf("ntfy topic: %v", err)
	}
	kube, err := inCluster()
	if err != nil {
		log.Fatalf("kubernetes: %v", err)
	}
	httpc := &http.Client{Timeout: 10 * time.Second}
	s := &server{
		kube:  kube,
		prom:  &httpJSON{base: strings.TrimRight(os.Getenv("PROMETHEUS_URL"), "/"), http: httpc},
		loki:  &httpJSON{base: strings.TrimRight(os.Getenv("LOKI_URL"), "/"), http: httpc},
		ntfy:  &ntfyClient{topic: topic, http: httpc},
		sent:  &counter{n: map[notifyKey]uint64{}},
		web:   &http.Client{Timeout: 15 * time.Second},
		phone: strings.TrimRight(os.Getenv("PHONE_ACTIONS_URL"), "/"),
		done:  map[string]time.Time{},
	}

	// The CronJob modes start in a fresh pod: kube-router lets its address
	// through Prometheus' NetworkPolicy only once it has synced, a few
	// seconds to a minute later ( "connection refused" until then, seen
	// 2026-11-28 ).
	if len(os.Args) > 1 {
		waitReachable(s.prom.base+"/-/ready", 90*time.Second)
	}
	// alert-diagnostics timeline: postmortem drafts ( a CronJob ).
	if len(os.Args) > 1 && os.Args[1] == "timeline" {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		if err := s.timelines(ctx, time.Now()); err != nil {
			log.Fatalf("timeline: %v", err)
		}
		return
	}
	// alert-diagnostics audit: the weekly report, once ( a CronJob ).
	if len(os.Args) > 1 && os.Args[1] == "audit" {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		body, err := s.audit(ctx, time.Now())
		if err != nil {
			log.Fatalf("audit: %v", err)
		}
		fmt.Println(body)
		if err := s.ntfy.send(ctx, "Alert audit: the last 7 days", body, ""); err != nil {
			log.Fatalf("audit: could not send to ntfy: %v", err)
		}
		return
	}

	s.sent.extra = func(b *strings.Builder) {
		s.driftMetrics(b, time.Now())
		s.backupMetrics(b)
		s.handMetrics(b)
		s.credentialMetrics(b)
	}
	go s.driftLoop()
	go s.backupLoop()
	go s.handLoop()
	go s.credentialLoop()

	mux := http.NewServeMux()
	mux.HandleFunc("/alert", s.handle)
	mux.HandleFunc("/metrics", s.sent.serve)
	mux.HandleFunc("/confirm", s.confirm)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok\n")) })
	log.Printf("alert-diagnostics listening on :8080")
	srv := &http.Server{Addr: ":8080", Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(srv.ListenAndServe())
}

func waitReachable(u string, max time.Duration) {
	c := &http.Client{Timeout: 5 * time.Second}
	deadline := time.Now().Add(max)
	for {
		resp, err := c.Get(u)
		if err == nil {
			resp.Body.Close()
			return
		}
		if time.Now().After(deadline) {
			log.Printf("%s still unreachable after %s: %v", u, max, err)
			return
		}
		time.Sleep(5 * time.Second)
	}
}
