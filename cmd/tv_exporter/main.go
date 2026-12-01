// Command tv_exporter serves Prometheus metrics for smart TVs, read through
// each TV's own remote-control interface.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"
)

const (
	pairPromptWait         = 60 * time.Second
	defaultSnapshotTimeout = 5 * time.Second
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "pair" {
		return runPair(ctx, args[1:], stdout, stderr, pairPromptWait)
	}
	return runServe(ctx, args, stderr)
}

func runServe(ctx context.Context, args []string, stderr io.Writer) int {
	flags := flag.NewFlagSet("tv_exporter", flag.ContinueOnError)
	flags.SetOutput(stderr)
	configPath := flags.String("config", "", "path to the YAML config file (required)")
	timeout := flags.Duration("snapshot-timeout", defaultSnapshotTimeout, "time limit for one TV's snapshot during a scrape")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *configPath == "" {
		fmt.Fprintln(stderr, "--config is required")
		flags.Usage()
		return 2
	}
	if *timeout <= 0 {
		fmt.Fprintln(stderr, "--snapshot-timeout must be positive")
		return 2
	}
	return serve(ctx, *configPath, *timeout, listenTCP, stderr)
}

func listenTCP(addr string) (net.Listener, error) {
	return net.Listen("tcp", addr)
}
