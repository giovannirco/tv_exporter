package webos_test

import (
	"context"
	"errors"
	"net"
	"slices"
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

func TestSnapshotDerivesScreenFromPowerState(t *testing.T) {
	cases := map[string]bool{
		"Active":         true,
		"Screen Off":     false,
		"Active Standby": false,
		"Suspend":        false,
		"Power Off":      false,
	}
	for powerState, wantScreen := range cases {
		t.Run(powerState, func(t *testing.T) {
			tv := webostest.NewTLS(t)
			tv.SetResponse("com.webos.service.tvpower/power/getPowerState", map[string]any{"state": powerState, "returnValue": true})
			c := newClient(t, options(tv, webostest.ClientKey))

			state := mustSnapshot(t, c)

			assertString(t, "PowerState", state.PowerState, powerState)
			assertBool(t, "ScreenOn", state.ScreenOn, wantScreen)
		})
	}
}

func TestSnapshotReadsTopLevelVolumeOfOlderFirmware(t *testing.T) {
	tv := webostest.NewTLS(t)
	tv.SetResponse("audio/getVolume", map[string]any{"volume": 21, "supportvolume": false, "returnValue": true})
	c := newClient(t, options(tv, webostest.ClientKey))

	state := mustSnapshot(t, c)

	assertInt(t, "VolumePercent", state.VolumePercent, 21)
}

func TestSnapshotOmitsFieldTheTVAnswersWithAnError(t *testing.T) {
	tv := webostest.NewTLS(t)
	tv.SetResponse("com.webos.service.tvpower/power/getPowerState", nil)
	c := newClient(t, options(tv, webostest.ClientKey))

	state := mustSnapshot(t, c)

	if state.PowerState != nil || state.ScreenOn != nil {
		t.Errorf("PowerState = %v ScreenOn = %v, want both nil", state.PowerState, state.ScreenOn)
	}
	assertInt(t, "VolumePercent", state.VolumePercent, 10)
	assertString(t, "Model", state.Model, "OLED55C1")
}

func TestSnapshotOmitsFieldWhenReturnValueIsFalse(t *testing.T) {
	tv := webostest.NewTLS(t)
	tv.SetResponse("audio/getStatus", map[string]any{"returnValue": false, "errorText": "not supported"})
	c := newClient(t, options(tv, webostest.ClientKey))

	state := mustSnapshot(t, c)

	if state.Muted != nil {
		t.Errorf("Muted = %v, want nil", *state.Muted)
	}
}

func TestSnapshotOmitsEmptyForegroundApp(t *testing.T) {
	tv := webostest.NewTLS(t)
	tv.SetResponse("com.webos.applicationManager/getForegroundAppInfo", map[string]any{"appId": "", "returnValue": true})
	c := newClient(t, options(tv, webostest.ClientKey))

	state := mustSnapshot(t, c)

	if state.ForegroundApp != nil {
		t.Errorf("ForegroundApp = %q, want nil", *state.ForegroundApp)
	}
}

func TestSnapshotRetriesUnsignedManifestAndRemembersIt(t *testing.T) {
	tv := webostest.NewTLS(t)
	tv.SetRejectSigned(true)
	c := newClient(t, options(tv, webostest.ClientKey))

	mustSnapshot(t, c)
	tv.DropConnections()
	snapshotUntilOK(t, c)

	regs := registrations(tv)
	if len(regs) != 3 {
		t.Fatalf("registrations = %d, want 3 (signed, unsigned, unsigned)", len(regs))
	}
	if _, signed := manifest(regs[0])["signatures"]; !signed {
		t.Error("first registration is not signed")
	}
	for _, reg := range regs[1:] {
		m := manifest(reg)
		if _, signed := m["signatures"]; signed {
			t.Error("retry still carries signatures")
		}
		if _, ok := m["signed"]; ok {
			t.Error("retry still carries the signed block")
		}
		if !slices.Contains(permissions(m), "READ_UPDATE_INFO") {
			t.Error("unsigned manifest lacks the signed permissions")
		}
	}
}

func TestSnapshotFailsForAKeyTheTVDoesNotKnowAndStopsTrying(t *testing.T) {
	tv := webostest.NewTLS(t)
	tv.SetPairing(webostest.PairingIgnore, 0)
	c := newClient(t, options(tv, "wrong-key"))

	_, err := snapshot(t, c)
	if !errors.Is(err, webos.ErrKeyRejected) {
		t.Fatalf("first Snapshot error = %v, want ErrKeyRejected", err)
	}
	_, err = snapshot(t, c)
	if !errors.Is(err, webos.ErrKeyRejected) {
		t.Fatalf("second Snapshot error = %v, want ErrKeyRejected", err)
	}
	if tv.Connections() != 1 {
		t.Errorf("connections = %d, want 1: a rejected key must not prompt the tv again", tv.Connections())
	}
}

func TestSnapshotTreatsRegistrationErrorWithKeyAsTransient(t *testing.T) {
	tv := webostest.NewTLS(t)
	tv.SetBooting(true)
	c := newClient(t, options(tv, webostest.ClientKey))

	_, err := snapshot(t, c)
	if err == nil {
		t.Fatal("Snapshot succeeded while the tv is booting")
	}
	if errors.Is(err, webos.ErrKeyRejected) || errors.Is(err, driver.ErrUnavailable) {
		t.Fatalf("error = %v, want a plain registration error", err)
	}

	tv.SetBooting(false)
	snapshotUntilOK(t, c)
}

func snapshotUntilOK(t *testing.T, c *webos.Client) driver.State {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		state, err := snapshot(t, c)
		if err == nil {
			return state
		}
		if time.Now().After(deadline) {
			t.Fatalf("Snapshot never succeeded, last error: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func manifest(m webostest.Message) map[string]any {
	out, _ := m.Payload["manifest"].(map[string]any)
	return out
}

func permissions(m map[string]any) []string {
	raw, _ := m["permissions"].([]any)
	out := make([]string, 0, len(raw))
	for _, p := range raw {
		s, _ := p.(string)
		out = append(out, s)
	}
	return out
}

func closedLoopbackPort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	return port
}

func silentLoopbackListener(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var held []net.Conn
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			held = append(held, c)
		}
	}()
	t.Cleanup(func() {
		_ = l.Close()
		<-done
		for _, c := range held {
			_ = c.Close()
		}
	})
	return l.Addr().(*net.TCPAddr).Port
}

func TestSnapshotReportsOffTVAsUnavailable(t *testing.T) {
	opts := webos.Options{
		Host:           "127.0.0.1",
		Port:           closedLoopbackPort(t),
		TLS:            true,
		ClientKey:      webostest.ClientKey,
		DialTimeout:    time.Second,
		RequestTimeout: time.Second,
		BackoffInitial: 50 * time.Millisecond,
		BackoffMax:     time.Second,
	}
	c := newClient(t, opts)

	_, err := snapshot(t, c)

	if !errors.Is(err, driver.ErrUnavailable) {
		t.Fatalf("error = %v, want ErrUnavailable", err)
	}
}

func TestSnapshotGivesUpDialingAfterDialTimeout(t *testing.T) {
	opts := webos.Options{
		Host:           "127.0.0.1",
		Port:           silentLoopbackListener(t),
		TLS:            true,
		ClientKey:      webostest.ClientKey,
		DialTimeout:    100 * time.Millisecond,
		RequestTimeout: time.Second,
		BackoffInitial: 50 * time.Millisecond,
		BackoffMax:     time.Second,
	}
	c := newClient(t, opts)

	start := time.Now()
	_, err := snapshot(t, c)
	elapsed := time.Since(start)

	if !errors.Is(err, driver.ErrUnavailable) {
		t.Fatalf("error = %v, want ErrUnavailable", err)
	}
	if elapsed > time.Second {
		t.Errorf("Snapshot took %s, want it bounded by the 100ms dial timeout", elapsed)
	}
}

func TestSnapshotBacksOffAfterAFailedConnect(t *testing.T) {
	tv := webostest.NewTLS(t)
	tv.SetBooting(true)
	opts := options(tv, webostest.ClientKey)
	opts.BackoffInitial = 200 * time.Millisecond
	c := newClient(t, opts)

	if _, err := snapshot(t, c); err == nil {
		t.Fatal("first Snapshot succeeded while the tv is booting")
	}
	_, err := snapshot(t, c)
	if !errors.Is(err, driver.ErrUnavailable) {
		t.Fatalf("Snapshot during backoff error = %v, want ErrUnavailable", err)
	}
	if tv.Connections() != 1 {
		t.Fatalf("connections = %d, want 1: no dial while backing off", tv.Connections())
	}

	tv.SetBooting(false)
	snapshotUntilOK(t, c)
	if tv.Connections() != 2 {
		t.Errorf("connections = %d, want 2", tv.Connections())
	}
}

func TestSnapshotTimesOutAnUnansweredRequestAndReconnects(t *testing.T) {
	tv := webostest.NewTLS(t)
	tv.DeleteResponse("audio/getVolume")
	opts := options(tv, webostest.ClientKey)
	opts.RequestTimeout = 100 * time.Millisecond
	c := newClient(t, opts)

	start := time.Now()
	_, err := snapshot(t, c)
	elapsed := time.Since(start)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want a deadline error", err)
	}
	if errors.Is(err, driver.ErrUnavailable) {
		t.Fatalf("error = %v, a timeout on a connected tv is not unavailability", err)
	}
	if elapsed > time.Second {
		t.Errorf("Snapshot took %s, want it bounded by the 100ms request timeout", elapsed)
	}

	tv.SetResponse("audio/getVolume", map[string]any{"volumeStatus": map[string]any{"volume": 30}, "returnValue": true})
	state := mustSnapshot(t, c)
	assertInt(t, "VolumePercent", state.VolumePercent, 30)
	if tv.Connections() != 2 {
		t.Errorf("connections = %d, want 2: a timed out connection is replaced", tv.Connections())
	}
}

func TestSnapshotIsBoundedByTheCallerContext(t *testing.T) {
	tv := webostest.NewTLS(t)
	tv.DeleteResponse("audio/getVolume")
	opts := options(tv, webostest.ClientKey)
	opts.RequestTimeout = 10 * time.Second
	c := newClient(t, opts)

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := c.Snapshot(ctx)

	if err == nil {
		t.Fatal("Snapshot succeeded without a volume reply")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("Snapshot took %s, want it bounded by the 150ms caller deadline", elapsed)
	}
}

func TestSnapshotReconnectsAfterTheConnectionDrops(t *testing.T) {
	tv := webostest.NewTLS(t)
	c := newClient(t, options(tv, webostest.ClientKey))
	mustSnapshot(t, c)

	tv.DropConnections()
	state := snapshotUntilOK(t, c)

	assertString(t, "Model", state.Model, "OLED55C1")
	if tv.Connections() != 2 {
		t.Errorf("connections = %d, want 2", tv.Connections())
	}
}

func TestSnapshotReusesTheConnection(t *testing.T) {
	tv := webostest.NewTLS(t)
	c := newClient(t, options(tv, webostest.ClientKey))

	mustSnapshot(t, c)
	mustSnapshot(t, c)

	if tv.Connections() != 1 {
		t.Errorf("connections = %d, want 1", tv.Connections())
	}
}

func TestSnapshotDoesNotWaitOnAHungTVToCloseTheConnection(t *testing.T) {
	tv := webostest.NewTLS(t)
	opts := options(tv, webostest.ClientKey)
	opts.RequestTimeout = 100 * time.Millisecond
	c := newClient(t, opts)
	mustSnapshot(t, c)

	tv.SetFrozen(true)
	start := time.Now()
	_, err := snapshot(t, c)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("Snapshot succeeded on a hung tv")
	}
	if elapsed > time.Second {
		t.Errorf("Snapshot took %s, want it bounded by the 100ms request timeout", elapsed)
	}
}

func TestSnapshotSpeaksPlainWebsocketWhenTLSIsOff(t *testing.T) {
	tv := webostest.New(t)
	opts := options(tv, webostest.ClientKey)
	opts.TLS = false
	c := newClient(t, opts)

	state := mustSnapshot(t, c)

	assertString(t, "Model", state.Model, "OLED55C1")
}
