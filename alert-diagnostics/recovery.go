package main

// The last good k3s backup, as metrics: kube-master's k3s-backup.sh
// ( infra projects/raspberry-k3s/backup/ ) writes the ConfigMap
// monitoring/k3s-backup-status after each upload to the VPS. With it,
// Prometheus knows how much cluster state a failure right now would lose
// ( the RPO, measured ), and the status page shows it.

import (
	"context"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"
)

type backupState struct {
	mu   sync.Mutex
	data map[string]string
}

func (s *server) backupLoop() {
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		var cm struct {
			Data map[string]string `json:"data"`
		}
		if err := s.kube.get(ctx, "/api/v1/namespaces/monitoring/configmaps/k3s-backup-status", nil, &cm); err != nil {
			log.Printf("backup status: %v", err)
		} else {
			s.backup.mu.Lock()
			s.backup.data = cm.Data
			s.backup.mu.Unlock()
		}
		cancel()
		time.Sleep(5 * time.Minute)
	}
}

func (s *server) backupMetrics(b *strings.Builder) {
	s.backup.mu.Lock()
	defer s.backup.mu.Unlock()
	for _, m := range []struct{ key, name, help string }{
		{"lastSuccess", "k3s_backup_last_success_timestamp_seconds", "When the last k3s backup reached the VPS."},
		{"sizeBytes", "k3s_backup_size_bytes", "Size of the last k3s backup."},
		{"durationSeconds", "k3s_backup_duration_seconds", "How long the last k3s backup took."},
	} {
		v, err := strconv.ParseFloat(s.backup.data[m.key], 64)
		if err != nil {
			continue
		}
		fmt.Fprintf(b, "# HELP %s %s\n# TYPE %s gauge\n%s %g\n", m.name, m.help, m.name, m.name, v)
	}
}
