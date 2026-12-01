package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/giovannirco/tv_exporter/internal/collector"
	"github.com/giovannirco/tv_exporter/internal/config"
	"github.com/giovannirco/tv_exporter/internal/driver"
	"github.com/giovannirco/tv_exporter/internal/driver/webos"
)

const (
	webosDialTimeout    = 3 * time.Second
	webosRequestTimeout = 2 * time.Second
	webosBackoffInitial = time.Second
	webosBackoffMax     = time.Minute
	shutdownTimeout     = 5 * time.Second
	readHeaderTimeout   = 10 * time.Second
)

type driverFactory func(tv config.TV, clientKey string) driver.Driver

var drivers = map[string]driverFactory{
	"webos": newWebOS,
}

func newWebOS(tv config.TV, clientKey string) driver.Driver {
	return webos.New(webos.Options{
		Host:           tv.Host,
		Port:           tv.Port,
		TLS:            tv.TLS,
		ClientKey:      clientKey,
		DialTimeout:    webosDialTimeout,
		RequestTimeout: webosRequestTimeout,
		BackoffInitial: webosBackoffInitial,
		BackoffMax:     webosBackoffMax,
	})
}

func serve(ctx context.Context, configPath string, timeout time.Duration, listen func(string) (net.Listener, error), stderr io.Writer) int {
	logger := slog.New(slog.NewTextHandler(stderr, nil))
	slog.SetDefault(logger)

	cfg, err := config.Load(configPath, slices.Sorted(maps.Keys(drivers)))
	if err != nil {
		fmt.Fprintf(stderr, "startup failed: %v\n", err)
		return 1
	}
	targets, err := buildTargets(cfg, timeout)
	if err != nil {
		fmt.Fprintf(stderr, "startup failed: %v\n", err)
		return 1
	}
	defer closeTargets(targets)

	listener, err := listen(cfg.Listen)
	if err != nil {
		fmt.Fprintf(stderr, "startup failed: listen %s: %v\n", cfg.Listen, err)
		return 1
	}
	return runHTTP(ctx, listener, targets, logger)
}

func buildTargets(cfg config.Config, timeout time.Duration) ([]collector.Target, error) {
	targets := make([]collector.Target, 0, len(cfg.TVs))
	for _, tv := range cfg.TVs {
		key, err := readClientKey(tv.ClientKeyFile)
		if err != nil {
			closeTargets(targets)
			return nil, fmt.Errorf("tv %q: %w", tv.Name, err)
		}
		targets = append(targets, collector.Target{
			Name:       tv.Name,
			DriverName: tv.Driver,
			Timeout:    timeout,
			TV:         drivers[tv.Driver](tv, key),
		})
	}
	return targets, nil
}

func readClientKey(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read client key: %w", err)
	}
	key := strings.TrimSpace(string(data))
	if key == "" {
		return "", fmt.Errorf("client key file %s is empty", path)
	}
	return key, nil
}

func closeTargets(targets []collector.Target) {
	for _, t := range targets {
		_ = t.TV.Close()
	}
}

func runHTTP(ctx context.Context, listener net.Listener, targets []collector.Target, logger *slog.Logger) int {
	registry := prometheus.NewRegistry()
	registry.MustRegister(collector.New(targets, time.Now))
	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.HandlerFor(registry, promhttp.HandlerOpts{}))
	server := &http.Server{Handler: mux, ReadHeaderTimeout: readHeaderTimeout}

	errs := make(chan error, 1)
	go func() { errs <- server.Serve(listener) }()
	logger.Info("serving metrics", "addr", listener.Addr().String(), "tvs", len(targets))

	select {
	case err := <-errs:
		logger.Error("http server stopped", "err", err)
		return 1
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Error("shutdown failed", "err", err)
		return 1
	}
	return 0
}
