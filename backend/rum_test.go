package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

func TestRUMObserve(t *testing.T) {
	cases := []struct {
		v    rumValue
		want bool
	}{
		{rumValue{"LCP", 1800}, true},
		{rumValue{"INP", 120}, true},
		{rumValue{"CLS", 0.04}, true},
		{rumValue{"CLS", 11}, false},
		{rumValue{"LCP", -1}, false},
		{rumValue{"LCP", 61000}, false},
		{rumValue{"XYZ", 1}, false},
	}
	for _, c := range cases {
		if got := rumObserve(c.v); got != c.want {
			t.Errorf("%+v: %v, want %v", c.v, got, c.want)
		}
	}
}

func rumPost(origin, body string) int {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/api/rum", handleRUM)
	req := httptest.NewRequest(http.MethodPost, "/api/rum", strings.NewReader(body))
	req.Header.Set("Content-Type", "text/plain;charset=UTF-8")
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w.Code
}

func TestRUMHandler(t *testing.T) {
	count := func() float64 {
		return testutil.ToFloat64(rumDropped.WithLabelValues("origin"))
	}
	o0 := count()
	if c := rumPost("https://pr-3-status.smega.eu", `[{"n":"LCP","v":900}]`); c != http.StatusNoContent {
		t.Fatalf("code %d", c)
	}
	if count() != o0+1 {
		t.Fatal("a preview's report was counted")
	}
	f0 := testutil.ToFloat64(rumDropped.WithLabelValues("format"))
	rumPost(rumOrigin, `not json`)
	if testutil.ToFloat64(rumDropped.WithLabelValues("format")) != f0+1 {
		t.Fatal("bad body not dropped")
	}
	s0 := testutil.ToFloat64(rumDropped.WithLabelValues("size"))
	rumPost(rumOrigin, `[`+strings.Repeat(`{"n":"LCP","v":1},`, 200)+`{"n":"LCP","v":1}]`)
	if testutil.ToFloat64(rumDropped.WithLabelValues("size")) != s0+1 {
		t.Fatal("oversized body not dropped")
	}
	v0 := testutil.ToFloat64(rumDropped.WithLabelValues("value"))
	if c := rumPost(rumOrigin, `[{"n":"LCP","v":1500},{"n":"INP","v":80},{"n":"LCP","v":-5}]`); c != http.StatusNoContent {
		t.Fatalf("code %d", c)
	}
	if testutil.ToFloat64(rumDropped.WithLabelValues("value")) != v0+1 {
		t.Fatal("the negative value wasn't dropped")
	}
}
