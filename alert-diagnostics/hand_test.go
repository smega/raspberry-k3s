package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestHandHoldsNewSeries(t *testing.T) {
	var h handState
	t0 := time.Unix(1_800_000_000, 0)
	k := handKey{"patch", "deployments", "system:admin"}
	h.add(k, 2, t0)
	if h.counts[k] != 0 {
		t.Fatalf("new series exported %v at once, want 0 first", h.counts[k])
	}
	h.add(k, 1, t0.Add(time.Minute))
	h.release(t0.Add(time.Minute))
	if h.counts[k] != 0 {
		t.Fatalf("released after 1 min: %v", h.counts[k])
	}
	h.release(t0.Add(handHold))
	if h.counts[k] != 3 {
		t.Fatalf("after the hold: %v, want 3", h.counts[k])
	}
	h.add(k, 4, t0.Add(handHold+time.Minute))
	if h.counts[k] != 7 {
		t.Fatalf("an old series is counted at once: %v, want 7", h.counts[k])
	}
}

// Windows follow each other: after a 15-minute gap, three windows are
// read, each ending on a 5-minute boundary, none twice.
func TestHandCountWindows(t *testing.T) {
	var calls int32
	var ends []int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		var ns int64
		json.Unmarshal([]byte(r.URL.Query().Get("time")), &ns)
		ends = append(ends, ns)
		w.Write([]byte(`{"data":{"result":[{"metric":{"verb":"get","objectRef_resource":"secrets","user_username":"system:admin"},"value":[0,"1"]}]}}`))
	}))
	defer srv.Close()
	s := &server{loki: &httpJSON{base: srv.URL, http: srv.Client()}}
	now := time.Date(2026, 11, 30, 12, 3, 0, 0, time.UTC)
	s.handCount(context.Background(), now) // first run: the latest window only
	s.handCount(context.Background(), now.Add(15*time.Minute))
	if calls != 4 {
		t.Fatalf("%d windows read, want 1 + 3", calls)
	}
	for i, e := range ends {
		end := time.Unix(0, e)
		if end.Minute()%5 != 0 || end.Second() != 0 {
			t.Fatalf("window %d ends at %s, not on a boundary", i, end)
		}
		if i > 0 && end.Sub(time.Unix(0, ends[i-1])) != handWindow {
			t.Fatalf("windows %d and %d don't follow each other", i-1, i)
		}
	}
	s.hand.release(now.Add(time.Hour))
	if got := s.hand.counts[handKey{"get", "secrets", "system:admin"}]; got != 4 {
		t.Fatalf("counted %v, want 4", got)
	}
}

func TestFormatHand(t *testing.T) {
	got := formatHand(map[string]float64{"pods": 5, "deployments": 2, "": 0.2}, 3, 1)
	want := "By hand, outside Flux: 7 changes ( pods 5, deployments 2 ), 1 from the phone; 3 Secret reads."
	if got != want {
		t.Fatalf("\n got %q\nwant %q", got, want)
	}
	if !strings.HasPrefix(formatHand(map[string]float64{}, 0, 0), "By hand, outside Flux: 0 changes,") {
		t.Fatal("empty week")
	}
}
