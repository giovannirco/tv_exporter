// Package config loads and validates the exporter's YAML configuration.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"slices"

	"go.yaml.in/yaml/v3"
)

const (
	defaultListen = ":9805"
	defaultPort   = 3001
	defaultTLS    = true
)

// Config is the validated exporter configuration.
type Config struct {
	Listen string
	TVs    []TV
}

// TV is one configured television.
type TV struct {
	Name          string
	Driver        string
	Host          string
	Port          int
	TLS           bool
	ClientKeyFile string
}

type rawConfig struct {
	Listen string  `yaml:"listen"`
	TVs    []rawTV `yaml:"tvs"`
}

type rawTV struct {
	Name          string `yaml:"name"`
	Driver        string `yaml:"driver"`
	Host          string `yaml:"host"`
	Port          *int   `yaml:"port"`
	TLS           *bool  `yaml:"tls"`
	ClientKeyFile string `yaml:"client_key_file"`
}

// Load reads the file at path, applies the documented defaults and
// validates every entry against the given driver names.
func Load(path string, drivers []string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config: %w", err)
	}

	var raw rawConfig
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&raw); err != nil {
		return Config{}, fmt.Errorf("parse config %s: %w", path, err)
	}

	cfg := build(raw)
	if err := validate(cfg, drivers); err != nil {
		return Config{}, fmt.Errorf("invalid config %s: %w", path, err)
	}
	return cfg, nil
}

func build(raw rawConfig) Config {
	cfg := Config{Listen: raw.Listen}
	if cfg.Listen == "" {
		cfg.Listen = defaultListen
	}
	for _, r := range raw.TVs {
		cfg.TVs = append(cfg.TVs, buildTV(r))
	}
	return cfg
}

func buildTV(r rawTV) TV {
	tv := TV{
		Name:          r.Name,
		Driver:        r.Driver,
		Host:          r.Host,
		Port:          defaultPort,
		TLS:           defaultTLS,
		ClientKeyFile: r.ClientKeyFile,
	}
	if r.Port != nil {
		tv.Port = *r.Port
	}
	if r.TLS != nil {
		tv.TLS = *r.TLS
	}
	return tv
}

func validate(cfg Config, drivers []string) error {
	if len(cfg.TVs) == 0 {
		return errors.New("at least one tv is required")
	}
	var errs []error
	seen := map[string]bool{}
	for i, tv := range cfg.TVs {
		if err := validateTV(tv, drivers, seen); err != nil {
			errs = append(errs, entryError(i, tv.Name, err))
		}
		seen[tv.Name] = true
	}
	return errors.Join(errs...)
}

func validateTV(tv TV, drivers []string, seen map[string]bool) error {
	switch {
	case tv.Name == "":
		return errors.New("name is required")
	case seen[tv.Name]:
		return errors.New("duplicate name")
	case tv.Driver == "":
		return errors.New("driver is required")
	case !slices.Contains(drivers, tv.Driver):
		return fmt.Errorf("unknown driver %q (known: %v)", tv.Driver, drivers)
	case tv.Host == "":
		return errors.New("host is required")
	case tv.Port < 1 || tv.Port > 65535:
		return fmt.Errorf("port %d is out of range", tv.Port)
	case tv.ClientKeyFile == "":
		return errors.New("client_key_file is required")
	}
	return nil
}

func entryError(index int, name string, err error) error {
	if name == "" {
		return fmt.Errorf("tvs[%d]: %w", index, err)
	}
	return fmt.Errorf("tvs[%d] %q: %w", index, name, err)
}
