package main

import (
	"context"
	"sort"
	"sync"
	"time"
)

// How out of date the cluster is, as alert-diagnostics measures it every
// 6 hours ( alert-diagnostics/drift.go ): the updates waiting, each with
// how long, and how long merged ones waited. Fixed queries only.
const (
	driftCacheTTL = 5 * time.Minute
	driftItems    = `max by (component, current, latest, source) (version_drift_days)`
	driftLead     = `max(version_drift_lead_time_days)`
	driftLeadN    = `max(version_drift_lead_time_count)`
	driftChecked  = `max(version_drift_check_timestamp_seconds)`
)

type driftUpdate struct {
	Component string  `json:"component"`
	Current   string  `json:"current,omitempty"`
	Latest    string  `json:"latest"`
	Source    string  `json:"source"`
	Days      float64 `json:"days"`
}

type driftInfo struct {
	Waiting      []driftUpdate `json:"waiting"`
	LeadTimeDays *float64      `json:"leadTimeDays"`
	LeadTimeN    *float64      `json:"leadTimeMerged"`
	CheckedAt    *int64        `json:"checkedAt"`
}

func (p *promClient) drift(ctx context.Context) (*driftInfo, error) {
	res, err := p.query(ctx, driftItems)
	if err != nil {
		return nil, err
	}
	info := &driftInfo{Waiting: []driftUpdate{}}
	for _, s := range res {
		if v, ok := sampleValue(s.Value); ok {
			info.Waiting = append(info.Waiting, driftUpdate{
				Component: s.Metric["component"], Current: s.Metric["current"],
				Latest: s.Metric["latest"], Source: s.Metric["source"], Days: round1(v),
			})
		}
	}
	sort.Slice(info.Waiting, func(i, j int) bool { return info.Waiting[i].Days > info.Waiting[j].Days })
	info.LeadTimeDays = roundPtr(p.scalar(ctx, driftLead), round1)
	info.LeadTimeN = p.scalar(ctx, driftLeadN)
	if v := p.scalar(ctx, driftChecked); v != nil {
		t := int64(*v)
		info.CheckedAt = &t
	}
	return info, nil
}

type driftCache struct {
	prom *promClient

	mu      sync.Mutex
	last    *driftInfo
	fetched time.Time
}

func (c *driftCache) get(ctx context.Context) (*driftInfo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.last != nil && time.Since(c.fetched) < driftCacheTTL {
		return c.last, nil
	}
	resp, err := c.prom.drift(ctx)
	if err != nil {
		return nil, err
	}
	c.last, c.fetched = resp, time.Now()
	return resp, nil
}
