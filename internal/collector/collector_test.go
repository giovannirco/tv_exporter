package collector_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/giovannirco/tv_exporter/internal/collector"
	"github.com/giovannirco/tv_exporter/internal/driver"
)

type fakeTV struct {
	mu    sync.Mutex
	state driver.State
	err   error
	block bool
}

func (f *fakeTV) Snapshot(ctx context.Context) (driver.State, error) {
	f.mu.Lock()
	state, err, block := f.state, f.err, f.block
	f.mu.Unlock()
	if block {
		<-ctx.Done()
		return driver.State{}, ctx.Err()
	}
	return state, err
}

func (f *fakeTV) Close() error { return nil }

func (f *fakeTV) set(state driver.State, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.state, f.err = state, err
}

func ptr[T any](v T) *T { return &v }

func fullState() driver.State {
	return driver.State{
		PowerState:    ptr("Active"),
		ScreenOn:      ptr(true),
		ForegroundApp: ptr("netflix"),
		VolumePercent: ptr(12),
		Muted:         ptr(false),
		Model:         ptr("OLED55C1"),
		Firmware:      ptr("03.20.70"),
	}
}

var fixedNow = time.Unix(1700000000, 0)

func newCollector(targets ...collector.Target) *collector.Collector {
	return collector.New(targets, func() time.Time { return fixedNow })
}

func target(name string, tv driver.Driver) collector.Target {
	return collector.Target{Name: name, DriverName: "webos", Timeout: time.Second, TV: tv}
}

var stateMetrics = []string{
	"tv_up", "tv_info", "tv_power_state", "tv_screen_on", "tv_foreground_app_info",
	"tv_volume_percent", "tv_muted", "tv_last_seen_timestamp_seconds", "tv_snapshot_errors_total",
}

func TestCollectReportsAReachableTV(t *testing.T) {
	c := newCollector(target("living-room", &fakeTV{state: fullState()}))

	want := `
# HELP tv_foreground_app_info Application in the foreground, value is always 1.
# TYPE tv_foreground_app_info gauge
tv_foreground_app_info{app="netflix",tv="living-room"} 1
# HELP tv_info TV identity, value is always 1.
# TYPE tv_info gauge
tv_info{driver="webos",firmware="03.20.70",model="OLED55C1",tv="living-room"} 1
# HELP tv_last_seen_timestamp_seconds Unix time of the last successful snapshot.
# TYPE tv_last_seen_timestamp_seconds gauge
tv_last_seen_timestamp_seconds{tv="living-room"} 1.7e+09
# HELP tv_muted Whether the TV audio is muted (1) or not (0).
# TYPE tv_muted gauge
tv_muted{tv="living-room"} 0
# HELP tv_power_state Current power state as reported by the TV, value is always 1.
# TYPE tv_power_state gauge
tv_power_state{state="Active",tv="living-room"} 1
# HELP tv_screen_on Whether the screen is on (1) or off (0).
# TYPE tv_screen_on gauge
tv_screen_on{tv="living-room"} 1
# HELP tv_snapshot_errors_total Snapshots that failed with an error other than the TV being unreachable.
# TYPE tv_snapshot_errors_total counter
tv_snapshot_errors_total{tv="living-room"} 0
# HELP tv_up Whether the last snapshot of the TV succeeded (1) or not (0).
# TYPE tv_up gauge
tv_up{tv="living-room"} 1
# HELP tv_volume_percent Volume level, 0 to 100.
# TYPE tv_volume_percent gauge
tv_volume_percent{tv="living-room"} 12
`
	if err := testutil.CollectAndCompare(c, strings.NewReader(want), stateMetrics...); err != nil {
		t.Fatal(err)
	}
}

func TestCollectOmitsFieldsTheTVDidNotReport(t *testing.T) {
	c := newCollector(target("living-room", &fakeTV{state: driver.State{VolumePercent: ptr(0)}}))

	want := `
# HELP tv_info TV identity, value is always 1.
# TYPE tv_info gauge
tv_info{driver="webos",firmware="",model="",tv="living-room"} 1
# HELP tv_up Whether the last snapshot of the TV succeeded (1) or not (0).
# TYPE tv_up gauge
tv_up{tv="living-room"} 1
# HELP tv_volume_percent Volume level, 0 to 100.
# TYPE tv_volume_percent gauge
tv_volume_percent{tv="living-room"} 0
`
	names := []string{"tv_up", "tv_info", "tv_power_state", "tv_screen_on", "tv_foreground_app_info", "tv_volume_percent", "tv_muted"}
	if err := testutil.CollectAndCompare(c, strings.NewReader(want), names...); err != nil {
		t.Fatal(err)
	}
}

func TestCollectReportsAnUnreachableTVWithoutCountingAnError(t *testing.T) {
	tv := &fakeTV{err: fmt.Errorf("dial: %w", driver.ErrUnavailable)}
	c := newCollector(target("living-room", tv))

	want := `
# HELP tv_snapshot_errors_total Snapshots that failed with an error other than the TV being unreachable.
# TYPE tv_snapshot_errors_total counter
tv_snapshot_errors_total{tv="living-room"} 0
# HELP tv_up Whether the last snapshot of the TV succeeded (1) or not (0).
# TYPE tv_up gauge
tv_up{tv="living-room"} 0
`
	if err := testutil.CollectAndCompare(c, strings.NewReader(want), stateMetrics...); err != nil {
		t.Fatal(err)
	}
}

func TestCollectCountsErrorsAndKeepsLastSeen(t *testing.T) {
	tv := &fakeTV{state: fullState()}
	c := newCollector(target("living-room", tv))
	testutil.CollectAndCount(c)

	tv.set(driver.State{}, errors.New("request timed out"))
	testutil.CollectAndCount(c)

	want := `
# HELP tv_last_seen_timestamp_seconds Unix time of the last successful snapshot.
# TYPE tv_last_seen_timestamp_seconds gauge
tv_last_seen_timestamp_seconds{tv="living-room"} 1.7e+09
# HELP tv_snapshot_errors_total Snapshots that failed with an error other than the TV being unreachable.
# TYPE tv_snapshot_errors_total counter
tv_snapshot_errors_total{tv="living-room"} 2
# HELP tv_up Whether the last snapshot of the TV succeeded (1) or not (0).
# TYPE tv_up gauge
tv_up{tv="living-room"} 0
`
	if err := testutil.CollectAndCompare(c, strings.NewReader(want), stateMetrics...); err != nil {
		t.Fatal(err)
	}
}

func TestCollectReportsSnapshotDuration(t *testing.T) {
	c := newCollector(target("living-room", &fakeTV{state: fullState()}))

	if n := testutil.CollectAndCount(c, "tv_snapshot_duration_seconds"); n != 1 {
		t.Errorf("tv_snapshot_duration_seconds series = %d, want 1", n)
	}
}

func TestCollectQueriesTVsConcurrentlyWithinTheirTimeout(t *testing.T) {
	slow := func(name string) collector.Target {
		return collector.Target{Name: name, DriverName: "webos", Timeout: 300 * time.Millisecond, TV: &fakeTV{block: true}}
	}
	c := newCollector(slow("living-room"), slow("bedroom"), slow("kitchen"), target("office", &fakeTV{state: fullState()}))

	start := time.Now()
	problems, err := testutil.CollectAndLint(c)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	if len(problems) > 0 {
		t.Errorf("lint problems: %v", problems)
	}

	if elapsed > 800*time.Millisecond {
		t.Errorf("collect took %s, want three 300ms timeouts to run in parallel", elapsed)
	}
	want := `
# HELP tv_up Whether the last snapshot of the TV succeeded (1) or not (0).
# TYPE tv_up gauge
tv_up{tv="bedroom"} 0
tv_up{tv="kitchen"} 0
tv_up{tv="living-room"} 0
tv_up{tv="office"} 1
`
	if err := testutil.CollectAndCompare(c, strings.NewReader(want), "tv_up"); err != nil {
		t.Fatal(err)
	}
}

func TestCollectorRegistersWithoutSnapshotting(t *testing.T) {
	tv := &fakeTV{block: true}
	c := newCollector(collector.Target{Name: "living-room", DriverName: "webos", Timeout: time.Hour, TV: tv})

	done := make(chan error, 1)
	go func() { done <- prometheus.NewRegistry().Register(c) }()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Register: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Register blocked: Describe must not snapshot the TVs")
	}
}
