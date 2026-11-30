package main

import (
	"strings"
	"testing"
	"time"
)

func TestToken(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	now := time.Unix(1_800_000_000, 0)
	c := claim{Action: "restart", Target: "public-demo/status-api-primary", Nonce: "n1", Exp: now.Add(tokenTTL).Unix()}
	tok := sign(key, c)
	got, err := verify(key, tok, now)
	if err != nil || got != c {
		t.Fatalf("verify = %+v, %v", got, err)
	}
	if _, err := verify(key, tok, now.Add(31*time.Minute)); err == nil || err.Error() != "expired" {
		t.Errorf("31 minutes later: %v", err)
	}
	if _, err := verify([]byte("another key of thirty-two bytes!"), tok, now); err == nil {
		t.Error("another key verified")
	}
	// Changing the claim without the key breaks the signature.
	p, sig, _ := strings.Cut(tok, ".")
	forged := sign(key, claim{Action: "restart", Target: "kube-system/coredns", Exp: c.Exp})
	fp, _, _ := strings.Cut(forged, ".")
	if _, err := verify(key, fp+"."+sig, now); err == nil {
		t.Error("swapped payload verified")
	}
	if _, err := verify(key, p, now); err == nil {
		t.Error("unsigned token verified")
	}
}

func TestCheck(t *testing.T) {
	ok := []claim{
		{Action: "restart", Target: "public-demo/status-api-primary"},
		{Action: "restart", Target: "monitoring/alert-diagnostics"},
		{Action: "cordon", Target: "kube-slave2"},
		{Action: "uncordon", Target: "kube-slave2"},
		{Action: "silence", Target: "TargetDown/monitoring"},
		{Action: "silence", Target: "Watchdog"},
	}
	for _, c := range ok {
		if err := check(c); err != nil {
			t.Errorf("%+v refused: %v", c, err)
		}
	}
	bad := []claim{
		{Action: "restart", Target: "kube-system/coredns"},
		{Action: "restart", Target: "flux-system/source-controller"},
		{Action: "restart", Target: "public-demo"},
		{Action: "restart", Target: "public-demo/../x"},
		{Action: "delete", Target: "public-demo/status-api"},
		{Action: "cordon", Target: "kube-slave2; rm"},
		{Action: "silence", Target: "a b"},
	}
	for _, c := range bad {
		if err := check(c); err == nil {
			t.Errorf("%+v allowed", c)
		}
	}
}

func TestNewKey(t *testing.T) {
	a, err := newKey()
	if err != nil || len(a) != 64 {
		t.Fatalf("key %q, %v: want 64 hex characters", a, err)
	}
	b, _ := newKey()
	if a == b {
		t.Fatal("two keys alike")
	}
}
