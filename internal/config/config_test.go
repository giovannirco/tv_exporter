package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/giovannirco/tv_exporter/internal/config"
)

var drivers = []string{"webos"}

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadAppliesDocumentedDefaults(t *testing.T) {
	path := writeConfig(t, `
tvs:
  - name: living-room
    driver: webos
    host: 192.0.2.10
    client_key_file: /etc/tv_exporter/living-room.key
`)

	cfg, err := config.Load(path, drivers)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if cfg.Listen != ":9805" {
		t.Errorf("Listen = %q, want :9805", cfg.Listen)
	}
	if len(cfg.TVs) != 1 {
		t.Fatalf("len(TVs) = %d, want 1", len(cfg.TVs))
	}
	want := config.TV{
		Name:          "living-room",
		Driver:        "webos",
		Host:          "192.0.2.10",
		Port:          3001,
		TLS:           true,
		ClientKeyFile: "/etc/tv_exporter/living-room.key",
	}
	if cfg.TVs[0] != want {
		t.Errorf("TV = %+v, want %+v", cfg.TVs[0], want)
	}
}

func TestLoadKeepsExplicitValues(t *testing.T) {
	path := writeConfig(t, `
listen: "127.0.0.1:9999"
tvs:
  - name: living-room
    driver: webos
    host: 192.0.2.10
    port: 3000
    tls: false
    client_key_file: living-room.key
`)

	cfg, err := config.Load(path, drivers)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if cfg.Listen != "127.0.0.1:9999" {
		t.Errorf("Listen = %q", cfg.Listen)
	}
	tv := cfg.TVs[0]
	if tv.Port != 3000 || tv.TLS {
		t.Errorf("Port = %d TLS = %v, want 3000 false", tv.Port, tv.TLS)
	}
}

func TestLoadRejectsInvalidConfig(t *testing.T) {
	cases := map[string]struct {
		body string
		want string
	}{
		"unknown driver": {
			body: `
tvs:
  - {name: living-room, driver: tizen, host: 192.0.2.10, client_key_file: k}
`,
			want: `tvs[0] "living-room": unknown driver "tizen"`,
		},
		"missing host": {
			body: `
tvs:
  - {name: living-room, driver: webos, client_key_file: k}
`,
			want: `tvs[0] "living-room": host is required`,
		},
		"duplicate name": {
			body: `
tvs:
  - {name: living-room, driver: webos, host: 192.0.2.10, client_key_file: k}
  - {name: living-room, driver: webos, host: 192.0.2.11, client_key_file: k}
`,
			want: `tvs[1] "living-room": duplicate name`,
		},
		"missing name": {
			body: `
tvs:
  - {driver: webos, host: 192.0.2.10, client_key_file: k}
`,
			want: `tvs[0]: name is required`,
		},
		"missing driver": {
			body: `
tvs:
  - {name: living-room, host: 192.0.2.10, client_key_file: k}
`,
			want: `tvs[0] "living-room": driver is required`,
		},
		"missing key file": {
			body: `
tvs:
  - {name: living-room, driver: webos, host: 192.0.2.10}
`,
			want: `tvs[0] "living-room": client_key_file is required`,
		},
		"port out of range": {
			body: `
tvs:
  - {name: living-room, driver: webos, host: 192.0.2.10, port: 70000, client_key_file: k}
`,
			want: `tvs[0] "living-room": port 70000 is out of range`,
		},
		"no tvs": {
			body: `listen: ":9805"`,
			want: "at least one tv is required",
		},
		"unknown field": {
			body: `
tvs:
  - {name: living-room, driver: webos, host: 192.0.2.10, client_key_file: k, colour: red}
`,
			want: "field colour not found",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := config.Load(writeConfig(t, tc.body), drivers)
			if err == nil {
				t.Fatal("Load succeeded, want error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %q, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestLoadReportsMissingFile(t *testing.T) {
	_, err := config.Load(filepath.Join(t.TempDir(), "absent.yaml"), drivers)
	if err == nil {
		t.Fatal("Load succeeded, want error")
	}
	if !strings.Contains(err.Error(), "absent.yaml") {
		t.Errorf("error = %q, want the path in it", err)
	}
}
