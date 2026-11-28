package main

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"sync"
	"time"
)

// What the whole cluster draws from the wall, from a metering smart plug in
// front of the USB hub that feeds all four Pis ( monitoring/home-power-rules.yaml ).
// Fixed queries only, like traffic.go.

const (
	powerCacheTTL = time.Minute
	powerNow      = `cluster:power_watts`
	powerAvg24h   = `avg_over_time(cluster:power_watts[24h])`
	powerMax24h   = `max_over_time(cluster:power_watts[24h])`
	powerMonthKWh = `cluster:energy_kwh:30d_projected`
	powerCurrent  = `max(homeassistant_sensor_current_a{job="home-assistant"})`
	// The plug reports whole hundredths of an amp, so the raw line only
	// jumps between two or three values; the chart uses 15-minute averages.
	powerCurrentSmooth = `max(avg_over_time(homeassistant_sensor_current_a{job="home-assistant"}[15m]))`
	// Real power over apparent power ( volts x amps ): USB power supplies
	// draw current in short pulses, so the amps are about twice what the
	// watts suggest.
	powerFactor = `cluster:power_watts / (max(homeassistant_sensor_voltage_v{job="home-assistant"}) * ` + powerCurrent + `)`
	// The first reading in the window: the plug went in on 2026-11-24, so
	// "the last 24 hours" may be shorter.
	powerSince = `min_over_time(timestamp(cluster:power_watts)[24h:5m])`
	// Unit rate of the home's electricity tariff, GBP per kWh ( 26.32p,
	// 2026-11-24 ). Standing charge left out: it's paid with or without
	// the cluster.
	powerTariffGBP = 0.2632

	// The charts: the last day in 5-minute points, and the 24-hour average
	// over the last week in hourly points.
	powerDayStep  = 5 * time.Minute
	powerWeek     = 7 * 24 * time.Hour
	powerWeekStep = time.Hour

	// Where the watts go ( monitoring/home-power-rules.yaml ): the plug
	// can't tell who used what, so the draw is split by CPU time at the
	// measured watts per busy core; what CPU doesn't explain is the floor.
	powerFloor24h = `avg_over_time(cluster:power_watts:floor[24h])`
	powerByNS24h  = `topk(6, avg_over_time(namespace:power_watts:cpu[24h]))`
	powerSys24h   = `avg_over_time(cluster:power_watts:system[24h])`
	powerCPU24h   = `sum(avg_over_time(namespace:power_watts:cpu[24h])) + avg_over_time(cluster:power_watts:system[24h])`
	// The public traffic's share: Kong and the two public apps, over the
	// requests Kong served in the same day.
	powerReqWork = `sum(avg_over_time(namespace:power_watts:cpu{namespace=~"kong|public-demo|public-dashboard"}[24h])) * 86400`
	powerReqAll  = `avg_over_time(cluster:power_watts[24h]) * 86400`
	powerReqs24h = `sum(increase(kong_http_requests_total[24h]))`
	// A release: the CPU seconds the canary namespace and Flagger used
	// while it ran, minus the same length of time just before it.
	releaseCPU = `scalar(cluster:watts_per_busy_core) * sum(increase(container_cpu_usage_seconds_total{container!="",namespace=~"public-demo|flagger-system"}[%ds] @ %d))`
)

type powerInfo struct {
	Watts       *float64 `json:"watts"`
	AvgWatts    *float64 `json:"avgWatts"`
	MaxWatts    *float64 `json:"maxWatts"`
	MonthKWh    *float64 `json:"monthKWh"`
	MonthCost   *float64 `json:"monthCostGBP"`
	TariffGBP   float64  `json:"tariffGBPPerKWh"`
	Since       *int64   `json:"since"`
	WindowHours int      `json:"windowHours"`
	CurrentA    *float64 `json:"currentA"`
	PowerFactor *float64 `json:"powerFactor"`

	FloorWatts      *float64      `json:"floorWatts"`
	CPUWatts        *float64      `json:"cpuWatts"`
	ByNamespace     []namespaceW  `json:"byNamespace"`
	JoulesPerReq    *float64      `json:"joulesPerRequest"`
	JoulesPerReqAll *float64      `json:"joulesPerRequestAllIn"`
	Requests24h     *float64      `json:"requests24h"`
	LastRelease     *releasePower `json:"lastRelease"`

	WattsHistory   []point `json:"wattsHistory"`
	AvgHistory     []point `json:"avgHistory"`
	CurrentHistory []point `json:"currentHistory"`
}

type namespaceW struct {
	Namespace string  `json:"namespace"`
	Watts     float64 `json:"watts"`
}

type releasePower struct {
	StartedAt int64   `json:"startedAt"`
	Seconds   int64   `json:"seconds"`
	Joules    float64 `json:"joules"`
}

// breakdown fills in where the watts go. Each part is optional: the rules
// need a day of data, and the page shows what there is.
func (p *promClient) breakdown(ctx context.Context, info *powerInfo) {
	info.FloorWatts = roundPtr(p.scalar(ctx, powerFloor24h), round1)
	info.CPUWatts = roundPtr(p.scalar(ctx, powerCPU24h), round1)
	if res, err := p.query(ctx, powerByNS24h); err == nil {
		for _, s := range res {
			if v, ok := sampleValue(s.Value); ok {
				info.ByNamespace = append(info.ByNamespace, namespaceW{s.Metric["namespace"], round3(v)})
			}
		}
		if v := p.scalar(ctx, powerSys24h); v != nil {
			info.ByNamespace = append(info.ByNamespace, namespaceW{"( k3s and the OS )", round3(*v)})
		}
		sort.Slice(info.ByNamespace, func(i, j int) bool { return info.ByNamespace[i].Watts > info.ByNamespace[j].Watts })
	}
	reqs := p.scalar(ctx, powerReqs24h)
	if reqs != nil && *reqs >= 1 {
		r := float64(int64(*reqs + 0.5))
		info.Requests24h = &r
		if work := p.scalar(ctx, powerReqWork); work != nil {
			v := round3(*work / *reqs)
			info.JoulesPerReq = &v
		}
		if all := p.scalar(ctx, powerReqAll); all != nil {
			v := round1(*all / *reqs)
			info.JoulesPerReqAll = &v
		}
	}
	if rel, err := p.release(ctx); err == nil && rel.StartedAt != nil && rel.FinishedAt != nil {
		d := *rel.FinishedAt - *rel.StartedAt
		during := p.scalar(ctx, fmt.Sprintf(releaseCPU, d, *rel.FinishedAt))
		before := p.scalar(ctx, fmt.Sprintf(releaseCPU, d, *rel.StartedAt))
		if d > 0 && during != nil && before != nil {
			j := *during - *before
			if j < 0 {
				j = 0
			}
			info.LastRelease = &releasePower{StartedAt: *rel.StartedAt, Seconds: d, Joules: round1(j)}
		}
	}
}

func roundPtr(v *float64, round func(float64) float64) *float64 {
	if v == nil {
		return nil
	}
	r := round(*v)
	return &r
}

func (p *promClient) power(ctx context.Context) (*powerInfo, error) {
	info := &powerInfo{WindowHours: 24, TariffGBP: powerTariffGBP}
	now, err := p.query(ctx, powerNow)
	if err != nil {
		return nil, err
	}
	if len(now) > 0 {
		if v, ok := sampleValue(now[0].Value); ok {
			info.Watts = &v
		}
	}
	info.AvgWatts = p.scalar(ctx, powerAvg24h)
	info.MaxWatts = p.scalar(ctx, powerMax24h)
	info.MonthKWh = p.scalar(ctx, powerMonthKWh)
	if info.MonthKWh != nil {
		c := *info.MonthKWh * powerTariffGBP
		info.MonthCost = &c
	}
	if since := p.scalar(ctx, powerSince); since != nil {
		s := int64(*since)
		info.Since = &s
	}
	info.CurrentA = p.scalar(ctx, powerCurrent)
	info.PowerFactor = p.scalar(ctx, powerFactor)
	p.breakdown(ctx, info)

	end := time.Now()
	info.WattsHistory = p.series(ctx, powerNow, end, historyWindow, powerDayStep, round1)
	info.AvgHistory = p.series(ctx, powerAvg24h, end, powerWeek, powerWeekStep, round1)
	info.CurrentHistory = p.series(ctx, powerCurrentSmooth, end, historyWindow, powerDayStep, round3)
	return info, nil
}

// series runs a range query for one series. Failures only cost the chart,
// not the numbers above it.
func (p *promClient) series(ctx context.Context, q string, end time.Time, window, step time.Duration, round func(float64) float64) []point {
	res, err := p.get(ctx, "/api/v1/query_range", url.Values{
		"query": {q},
		"start": {strconv.FormatInt(end.Add(-window).Unix(), 10)},
		"end":   {strconv.FormatInt(end.Unix(), 10)},
		"step":  {strconv.Itoa(int(step.Seconds()))},
	})
	if err != nil || len(res) == 0 {
		return nil
	}
	pts := make([]point, 0, len(res[0].Values))
	for _, pair := range res[0].Values {
		t, okT := sampleTime(pair)
		v, okV := sampleValue(pair)
		if okT && okV {
			pts = append(pts, point{T: t, V: round(v)})
		}
	}
	return pts
}

func round3(v float64) float64 {
	return float64(int64(v*1000+0.5)) / 1000
}

type powerCache struct {
	prom *promClient

	mu      sync.Mutex
	last    *powerInfo
	fetched time.Time
}

func (c *powerCache) get(ctx context.Context) (*powerInfo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.last != nil && time.Since(c.fetched) < powerCacheTTL {
		return c.last, nil
	}
	resp, err := c.prom.power(ctx)
	if err != nil {
		return nil, err
	}
	c.last, c.fetched = resp, time.Now()
	return resp, nil
}
