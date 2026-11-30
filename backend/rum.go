package main

import (
	"encoding/json"
	"io"
	"math"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
)

// Real user monitoring: the status page measures its own load in the
// visitor's browser ( Web Vitals, frontend/src/rum.js ) and sends the
// numbers here once, when the tab is hidden. No cookie, no id, nothing
// about the visitor: only the values, into histograms. The SLOs on them
// are in slo/rum.yaml; the page shows them under "What visitors got".
//
// Anyone can post here, so the numbers are a measurement, not evidence:
// values outside what a browser can report are dropped, only the status
// page's own origin counts ( a preview would skew it ), and Kong's
// per-client rate limit applies like everywhere.

const rumOrigin = "https://status.smega.eu"

var rumMetrics = map[string]prometheus.Histogram{
	// Google's "good" limits are bucket edges: LCP 2.5 s, INP 200 ms,
	// CLS 0.1, FCP 1.8 s, TTFB 0.8 s.
	"LCP":  rumHistogram("lcp_seconds", "Largest Contentful Paint: when the main content showed.", []float64{0.5, 1, 1.5, 2, 2.5, 3, 4, 6, 10}),
	"INP":  rumHistogram("inp_seconds", "Interaction to Next Paint: the slowest response to a click or key, roughly.", []float64{0.05, 0.1, 0.2, 0.3, 0.5, 1}),
	"CLS":  rumHistogram("cls", "Cumulative Layout Shift: how much the page jumped while loading ( no unit ).", []float64{0.01, 0.05, 0.1, 0.25, 0.5}),
	"FCP":  rumHistogram("fcp_seconds", "First Contentful Paint: when anything showed.", []float64{0.5, 1, 1.8, 3, 6}),
	"TTFB": rumHistogram("ttfb_seconds", "Time to First Byte, as the browser saw it.", []float64{0.1, 0.2, 0.4, 0.8, 1.8}),
}

var rumDropped = prometheus.NewCounterVec(prometheus.CounterOpts{
	Name: "status_web_rum_dropped_total",
	Help: "Web Vitals reports not counted, by reason.",
}, []string{"reason"})

func rumHistogram(name, help string, buckets []float64) prometheus.Histogram {
	return prometheus.NewHistogram(prometheus.HistogramOpts{
		Name: "status_web_rum_" + name, Help: help, Buckets: buckets,
	})
}

func init() {
	for _, h := range rumMetrics {
		requestRegistry.MustRegister(h)
	}
	requestRegistry.MustRegister(rumDropped)
}

type rumValue struct {
	Name  string  `json:"n"`
	Value float64 `json:"v"`
}

// rumObserve counts one report; false when it can't be real.
func rumObserve(r rumValue) bool {
	h, ok := rumMetrics[r.Name]
	if !ok || math.IsNaN(r.Value) || r.Value < 0 {
		return false
	}
	v := r.Value
	if r.Name == "CLS" {
		if v > 10 {
			return false
		}
	} else {
		if v > 60000 { // ms; a minute is no page load, it's a tab left open
			return false
		}
		v /= 1000
	}
	h.Observe(v)
	return true
}

// handleRUM: POST /api/rum, a JSON array of {n, v} sent as text/plain
// ( a simple request: sendBeacon needs no CORS preflight that way ).
// Always 204: the browser doesn't look, and a refusal would only tell a
// bot what to change.
func handleRUM(c *gin.Context) {
	defer c.Status(http.StatusNoContent)
	if c.GetHeader("Origin") != rumOrigin {
		rumDropped.WithLabelValues("origin").Inc()
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 2048))
	if err != nil {
		rumDropped.WithLabelValues("size").Inc()
		return
	}
	var vals []rumValue
	if json.Unmarshal(body, &vals) != nil || len(vals) > 10 {
		rumDropped.WithLabelValues("format").Inc()
		return
	}
	for _, v := range vals {
		if !rumObserve(v) {
			rumDropped.WithLabelValues("value").Inc()
		}
	}
}
