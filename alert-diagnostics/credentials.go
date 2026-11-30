package main

// When the credentials that rotate themselves last changed, as metrics:
// the same series credentials/render.py ( private repo ) records for the
// ones a person rotates, so one rule, CredentialRotationDue, covers both.
// Today one: phone-actions' signing key ( phone-actions/rotate.go writes
// the time into a ConfigMap; this may read only that ConfigMap ).

import (
	"context"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"
)

var autoRotated = []struct{ credential, configMap string }{
	{"phone-actions-signing-key", "/api/v1/namespaces/phone-actions/configmaps/phone-actions-key-rotation"},
}

type credentialState struct {
	mu      sync.Mutex
	changed map[string]int64
}

func (s *server) credentialLoop() {
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		for _, a := range autoRotated {
			var cm struct {
				Data map[string]string `json:"data"`
			}
			if err := s.kube.get(ctx, a.configMap, nil, &cm); err != nil {
				log.Printf("credential %s: %v", a.credential, err)
				continue
			}
			ts, err := strconv.ParseInt(cm.Data["rotatedAt"], 10, 64)
			if err != nil {
				continue // never rotated yet: no series, CredentialRotationMissing fires
			}
			s.creds.mu.Lock()
			if s.creds.changed == nil {
				s.creds.changed = map[string]int64{}
			}
			s.creds.changed[a.credential] = ts
			s.creds.mu.Unlock()
		}
		cancel()
		time.Sleep(5 * time.Minute)
	}
}

// credentialMetrics: appended to /metrics.
func (s *server) credentialMetrics(b *strings.Builder) {
	s.creds.mu.Lock()
	defer s.creds.mu.Unlock()
	if len(s.creds.changed) == 0 {
		return
	}
	b.WriteString("# HELP credential_changed_timestamp_seconds When a credential last changed ( the self-rotating ones; render.py records the rest ).\n")
	b.WriteString("# TYPE credential_changed_timestamp_seconds gauge\n")
	for _, a := range autoRotated {
		if ts, ok := s.creds.changed[a.credential]; ok {
			fmt.Fprintf(b, "credential_changed_timestamp_seconds{credential=\"%s\",rotation=\"auto\"} %d\n", a.credential, ts)
		}
	}
}
