// Package collector exposes TV snapshots as Prometheus metrics.
package collector

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/giovannirco/tv_exporter/internal/driver"
)

// Target is one TV to snapshot at scrape time.
type Target struct {
	Name       string
	DriverName string
	Timeout    time.Duration
	TV         driver.Driver
}

var (
	labelTV = []string{"tv"}

	descUp            = prometheus.NewDesc("tv_up", "Whether the last snapshot of the TV succeeded (1) or not (0).", labelTV, nil)
	descInfo          = prometheus.NewDesc("tv_info", "TV identity, value is always 1.", []string{"tv", "driver", "model", "firmware"}, nil)
	descPowerState    = prometheus.NewDesc("tv_power_state", "Current power state as reported by the TV, value is always 1.", []string{"tv", "state"}, nil)
	descScreenOn      = prometheus.NewDesc("tv_screen_on", "Whether the screen is on (1) or off (0).", labelTV, nil)
	descForegroundApp = prometheus.NewDesc("tv_foreground_app_info", "Application in the foreground, value is always 1.", []string{"tv", "app"}, nil)
	descVolume        = prometheus.NewDesc("tv_volume_percent", "Volume level, 0 to 100.", labelTV, nil)
	descMuted         = prometheus.NewDesc("tv_muted", "Whether the TV audio is muted (1) or not (0).", labelTV, nil)
	descLastSeen      = prometheus.NewDesc("tv_last_seen_timestamp_seconds", "Unix time of the last successful snapshot.", labelTV, nil)
	descDuration      = prometheus.NewDesc("tv_snapshot_duration_seconds", "Time the last snapshot took.", labelTV, nil)
	descErrors        = prometheus.NewDesc("tv_snapshot_errors_total", "Snapshots that failed with an error other than the TV being unreachable.", labelTV, nil)

	allDescs = []*prometheus.Desc{
		descUp, descInfo, descPowerState, descScreenOn, descForegroundApp,
		descVolume, descMuted, descLastSeen, descDuration, descErrors,
	}
)

// Collector snapshots every target concurrently on each scrape.
type Collector struct {
	targets []Target
	now     func() time.Time

	mu       sync.Mutex
	errors   map[string]float64
	lastSeen map[string]time.Time
}

// New returns a Collector for the targets; now is the clock for last-seen times.
func New(targets []Target, now func() time.Time) *Collector {
	return &Collector{
		targets:  targets,
		now:      now,
		errors:   map[string]float64{},
		lastSeen: map[string]time.Time{},
	}
}

// Describe sends the fixed descriptors of every metric.
func (c *Collector) Describe(ch chan<- *prometheus.Desc) {
	for _, d := range allDescs {
		ch <- d
	}
}

// Collect snapshots every target and sends its metrics.
func (c *Collector) Collect(ch chan<- prometheus.Metric) {
	var wg sync.WaitGroup
	for _, t := range c.targets {
		wg.Go(func() { c.collectTarget(ch, t) })
	}
	wg.Wait()
}

func (c *Collector) collectTarget(ch chan<- prometheus.Metric, t Target) {
	ctx, cancel := context.WithTimeout(context.Background(), t.Timeout)
	defer cancel()

	start := time.Now()
	state, err := t.TV.Snapshot(ctx)
	ch <- gauge(descDuration, time.Since(start).Seconds(), t.Name)

	up := err == nil
	c.record(t.Name, err)
	ch <- gauge(descUp, boolValue(up), t.Name)
	ch <- prometheus.MustNewConstMetric(descErrors, prometheus.CounterValue, c.errorCount(t.Name), t.Name)
	if seen, ok := c.lastSeenAt(t.Name); ok {
		ch <- gauge(descLastSeen, float64(seen.Unix()), t.Name)
	}
	if up {
		sendState(ch, t, state)
	}
}

func (c *Collector) record(name string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case err == nil:
		c.lastSeen[name] = c.now()
	case errors.Is(err, driver.ErrUnavailable):
		slog.Debug("tv unavailable", "tv", name, "err", err)
	default:
		c.errors[name]++
		slog.Warn("tv snapshot failed", "tv", name, "err", err)
	}
}

func (c *Collector) errorCount(name string) float64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.errors[name]
}

func (c *Collector) lastSeenAt(name string) (time.Time, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	seen, ok := c.lastSeen[name]
	return seen, ok
}

func sendState(ch chan<- prometheus.Metric, t Target, s driver.State) {
	ch <- gauge(descInfo, 1, t.Name, t.DriverName, deref(s.Model), deref(s.Firmware))
	if s.PowerState != nil {
		ch <- gauge(descPowerState, 1, t.Name, *s.PowerState)
	}
	if s.ScreenOn != nil {
		ch <- gauge(descScreenOn, boolValue(*s.ScreenOn), t.Name)
	}
	if s.ForegroundApp != nil {
		ch <- gauge(descForegroundApp, 1, t.Name, *s.ForegroundApp)
	}
	if s.VolumePercent != nil {
		ch <- gauge(descVolume, float64(*s.VolumePercent), t.Name)
	}
	if s.Muted != nil {
		ch <- gauge(descMuted, boolValue(*s.Muted), t.Name)
	}
}

func gauge(desc *prometheus.Desc, value float64, labels ...string) prometheus.Metric {
	return prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, value, labels...)
}

func boolValue(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
