package webos_test

import (
	"context"
	"testing"
	"time"

	"github.com/giovannirco/tv_exporter/internal/driver"
	"github.com/giovannirco/tv_exporter/internal/driver/webos"
	"github.com/giovannirco/tv_exporter/internal/driver/webos/webostest"
)

func options(tv *webostest.Server, key string) webos.Options {
	return webos.Options{
		Host:           tv.Host(),
		Port:           tv.Port(),
		TLS:            true,
		ClientKey:      key,
		DialTimeout:    time.Second,
		RequestTimeout: time.Second,
		BackoffInitial: 50 * time.Millisecond,
		BackoffMax:     time.Second,
	}
}

func newClient(t *testing.T, opts webos.Options) *webos.Client {
	t.Helper()
	c := webos.New(opts)
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func snapshot(t *testing.T, c *webos.Client) (driver.State, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return c.Snapshot(ctx)
}

func mustSnapshot(t *testing.T, c *webos.Client) driver.State {
	t.Helper()
	state, err := snapshot(t, c)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	return state
}

func registrations(tv *webostest.Server) []webostest.Message {
	var out []webostest.Message
	for _, m := range tv.Received() {
		if m.Type == "register" {
			out = append(out, m)
		}
	}
	return out
}

func TestSnapshotRegistersWithKeyAndReadsState(t *testing.T) {
	tv := webostest.NewTLS(t)
	c := newClient(t, options(tv, webostest.ClientKey))

	state := mustSnapshot(t, c)

	assertString(t, "PowerState", state.PowerState, "Active")
	assertBool(t, "ScreenOn", state.ScreenOn, true)
	assertString(t, "ForegroundApp", state.ForegroundApp, "com.webos.app.hdmi1")
	assertInt(t, "VolumePercent", state.VolumePercent, 10)
	assertBool(t, "Muted", state.Muted, false)
	assertString(t, "Model", state.Model, "OLED55C1")
	assertString(t, "Firmware", state.Firmware, "03.20.70")

	regs := registrations(tv)
	if len(regs) != 1 {
		t.Fatalf("registrations = %d, want 1", len(regs))
	}
	if regs[0].Payload["client-key"] != webostest.ClientKey {
		t.Errorf("register client-key = %v, want the configured key", regs[0].Payload["client-key"])
	}
	if regs[0].Payload["pairingType"] != "PROMPT" || regs[0].Payload["forcePairing"] != false {
		t.Errorf("register payload = %v, want pairingType PROMPT and forcePairing false", regs[0].Payload)
	}
}

func assertString(t *testing.T, name string, got *string, want string) {
	t.Helper()
	if got == nil {
		t.Errorf("%s = nil, want %q", name, want)
		return
	}
	if *got != want {
		t.Errorf("%s = %q, want %q", name, *got, want)
	}
}

func assertBool(t *testing.T, name string, got *bool, want bool) {
	t.Helper()
	if got == nil {
		t.Errorf("%s = nil, want %v", name, want)
		return
	}
	if *got != want {
		t.Errorf("%s = %v, want %v", name, *got, want)
	}
}

func assertInt(t *testing.T, name string, got *int, want int) {
	t.Helper()
	if got == nil {
		t.Errorf("%s = nil, want %d", name, want)
		return
	}
	if *got != want {
		t.Errorf("%s = %d, want %d", name, *got, want)
	}
}
