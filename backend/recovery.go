package main

import (
	"context"
	"encoding/json"
)

// What a failure would cost, measured rather than promised:
//
//	RPO  the cluster's state is backed up every 6 hours to the VPS; the
//	     age of the last good backup is what would be lost right now
//	     ( k3s_backup_*, alert-diagnostics/recovery.go ). Everything else
//	     is in git ( Flux ), so it is lost only with GitHub.
//	RTO  the weekly restore test brings the newest backup up as a
//	     throwaway k3s server and checks its contents ( its duration, via
//	     RunGuard and the checker's data ); rebuilding the whole cluster
//	     from git was timed once, by hand.
const (
	backupEveryHours = 6
	// 2026-11-18: an empty k3s, two keys, Flux; every app running after
	// 9.6 minutes ( infra projects/raspberry-k3s/rto/ ).
	rebuildFromGitSeconds = 576
	rebuildMeasuredOn     = "2026-11-18"
)

type recoveryInfo struct {
	BackupLastAt          *int64   `json:"backupLastAt"`
	BackupSizeBytes       *float64 `json:"backupSizeBytes"`
	BackupEveryHours      int      `json:"backupEveryHours"`
	RestoreTestAt         string   `json:"restoreTestAt,omitempty"`
	RestoreTestOK         *bool    `json:"restoreTestOk"`
	RestoreTestSeconds    *float64 `json:"restoreTestSeconds"`
	RebuildFromGitSeconds int      `json:"rebuildFromGitSeconds"`
	RebuildMeasuredOn     string   `json:"rebuildMeasuredOn"`
}

func recovery(ctx context.Context, p *promClient, status *statusFile) *recoveryInfo {
	info := &recoveryInfo{BackupEveryHours: backupEveryHours, RebuildFromGitSeconds: rebuildFromGitSeconds, RebuildMeasuredOn: rebuildMeasuredOn}
	if v := p.scalar(ctx, `max(k3s_backup_last_success_timestamp_seconds)`); v != nil {
		t := int64(*v)
		info.BackupLastAt = &t
	}
	info.BackupSizeBytes = p.scalar(ctx, `max(k3s_backup_size_bytes)`)
	if plain, _, err := status.get(); err == nil {
		var d struct {
			Watchers struct {
				RestoreTest *struct {
					LastStatus string   `json:"lastStatus"`
					LastAt     string   `json:"lastAt"`
					DurationMs *float64 `json:"durationMs"`
				} `json:"restoreTest"`
			} `json:"watchers"`
		}
		if json.Unmarshal(plain, &d) == nil && d.Watchers.RestoreTest != nil {
			r := d.Watchers.RestoreTest
			ok := r.LastStatus == "ok"
			info.RestoreTestOK, info.RestoreTestAt = &ok, r.LastAt
			if r.DurationMs != nil {
				s := *r.DurationMs / 1000
				info.RestoreTestSeconds = &s
			}
		}
	}
	return info
}
