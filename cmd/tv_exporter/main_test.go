package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/giovannirco/tv_exporter/internal/driver/webos/webostest"
)

func TestPairWritesTheKeyWithOwnerOnlyModeAndNeverPrintsIt(t *testing.T) {
	tv := webostest.NewTLS(t)
	out := filepath.Join(t.TempDir(), "living-room.key")
	if err := os.WriteFile(out, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer

	code := runPair(context.Background(), []string{"--host", tv.Host(), "--port", strconv.Itoa(tv.Port()), "--out", out}, &stdout, &stderr, 5*time.Second)

	if code != 0 {
		t.Fatalf("exit code = %d, stderr = %s", code, stderr.String())
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != webostest.NewClientKey+"\n" {
		t.Errorf("key file = %q, want the paired key", data)
	}
	info, err := os.Stat(out)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Errorf("mode = %o, want 600", mode)
	}
	if strings.Contains(stdout.String()+stderr.String(), webostest.NewClientKey) {
		t.Error("the key was printed")
	}
}

func TestPairFailsWithoutWritingWhenThePromptIsRejected(t *testing.T) {
	tv := webostest.NewTLS(t)
	tv.SetPairing(webostest.PairingReject, 0)
	out := filepath.Join(t.TempDir(), "living-room.key")
	var stdout, stderr bytes.Buffer

	code := runPair(context.Background(), []string{"--host", tv.Host(), "--port", strconv.Itoa(tv.Port()), "--out", out}, &stdout, &stderr, 5*time.Second)

	if code == 0 {
		t.Fatal("exit code = 0, want failure")
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Errorf("key file exists after a rejected prompt: %v", err)
	}
	if !strings.Contains(stderr.String(), "rejected") {
		t.Errorf("stderr = %q, want the reason", stderr.String())
	}
}

func TestPairStopsWaitingForThePrompt(t *testing.T) {
	tv := webostest.NewTLS(t)
	tv.SetPairing(webostest.PairingIgnore, 0)
	out := filepath.Join(t.TempDir(), "living-room.key")
	var stdout, stderr bytes.Buffer

	start := time.Now()
	code := runPair(context.Background(), []string{"--host", tv.Host(), "--port", strconv.Itoa(tv.Port()), "--out", out}, &stdout, &stderr, 200*time.Millisecond)

	if code == 0 {
		t.Fatal("exit code = 0, want failure")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("pair took %s, want it bounded by the 200ms prompt wait", elapsed)
	}
}

func TestPairRequiresHostAndOut(t *testing.T) {
	cases := map[string][]string{
		"no host": {"--out", "k"},
		"no out":  {"--host", "192.0.2.10"},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := runPair(context.Background(), args, &stdout, &stderr, time.Second); code != 2 {
				t.Errorf("exit code = %d, want 2", code)
			}
		})
	}
}

func writeFile(t *testing.T, dir, name, body string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestServeExposesMetricsOfAConfiguredTV(t *testing.T) {
	tv := webostest.NewTLS(t)
	dir := t.TempDir()
	key := writeFile(t, dir, "living-room.key", webostest.ClientKey+"\n", 0o600)
	cfgPath := writeFile(t, dir, "config.yaml", fmt.Sprintf(`
tvs:
  - name: living-room
    driver: webos
    host: %s
    port: %d
    client_key_file: %s
`, tv.Host(), tv.Port(), key), 0o600)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	var stderr bytes.Buffer
	done := make(chan int, 1)
	go func() { done <- serve(ctx, cfgPath, 5*time.Second, fixedListener(listener), &stderr) }()

	body := get(t, "http://"+listener.Addr().String()+"/metrics")
	cancel()
	if code := <-done; code != 0 {
		t.Errorf("serve exit code = %d, stderr = %s", code, stderr.String())
	}

	for _, want := range []string{
		`tv_up{tv="living-room"} 1`,
		`tv_info{driver="webos",firmware="03.20.70",model="OLED55C1",tv="living-room"} 1`,
		`tv_volume_percent{tv="living-room"} 10`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics lack %s", want)
		}
	}
	if strings.Contains(body, "go_goroutines") {
		t.Error("metrics include the default registry's go collector")
	}
}

func TestServeFailsFastOnInvalidSetup(t *testing.T) {
	dir := t.TempDir()
	empty := writeFile(t, dir, "empty.key", "\n", 0o600)
	cases := map[string]string{
		"invalid config": "tvs: []",
		"missing key file": `
tvs:
  - {name: living-room, driver: webos, host: 192.0.2.10, client_key_file: ` + filepath.Join(dir, "absent.key") + `}
`,
		"empty key file": `
tvs:
  - {name: living-room, driver: webos, host: 192.0.2.10, client_key_file: ` + empty + `}
`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			cfgPath := writeFile(t, t.TempDir(), "config.yaml", body, 0o600)
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			var stderr bytes.Buffer

			code := serve(context.Background(), cfgPath, 5*time.Second, fixedListener(listener), &stderr)

			if code != 1 {
				t.Errorf("exit code = %d, want 1", code)
			}
			if !strings.HasPrefix(stderr.String(), "startup failed: ") {
				t.Errorf("stderr = %q, want a plain startup failed message", stderr.String())
			}
		})
	}
}

func fixedListener(l net.Listener) func(string) (net.Listener, error) {
	return func(string) (net.Listener, error) { return l, nil }
}

func get(t *testing.T, url string) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		resp, err := http.Get(url)
		if err == nil {
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatal(err)
			}
			return string(body)
		}
		if time.Now().After(deadline) {
			t.Fatalf("GET %s: %v", url, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestRunRequiresConfigAndDispatchesPair(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), nil, &stdout, &stderr); code != 2 {
		t.Errorf("run without --config = %d, want 2", code)
	}
	if !strings.Contains(stderr.String(), "--config is required") {
		t.Errorf("stderr = %q", stderr.String())
	}

	stderr.Reset()
	if code := run(context.Background(), []string{"pair"}, &stdout, &stderr); code != 2 {
		t.Errorf("run pair without flags = %d, want 2", code)
	}
	if !strings.Contains(stderr.String(), "--host and --out are required") {
		t.Errorf("stderr = %q", stderr.String())
	}
}
