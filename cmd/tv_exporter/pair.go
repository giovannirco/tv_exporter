package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/giovannirco/tv_exporter/internal/driver/webos"
)

func runPair(ctx context.Context, args []string, stdout, stderr io.Writer, promptWait time.Duration) int {
	flags := flag.NewFlagSet("tv_exporter pair", flag.ContinueOnError)
	flags.SetOutput(stderr)
	host := flags.String("host", "", "TV address (required)")
	port := flags.Int("port", 3001, "TV SSAP port")
	out := flags.String("out", "", "file to write the client key to, mode 0600 (required)")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *host == "" || *out == "" {
		fmt.Fprintln(stderr, "--host and --out are required")
		flags.Usage()
		return 2
	}

	fmt.Fprintf(stdout, "Accept the pairing prompt on the TV within %s.\n", promptWait)
	ctx, cancel := context.WithTimeout(ctx, promptWait)
	defer cancel()
	key, err := webos.Pair(ctx, webos.PairOptions{Host: *host, Port: *port, TLS: true, DialTimeout: webosDialTimeout})
	if err != nil {
		fmt.Fprintf(stderr, "pairing failed: %v\n", err)
		return 1
	}
	if err := writeKey(*out, key); err != nil {
		fmt.Fprintf(stderr, "pairing succeeded but the key could not be saved: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "Paired. Client key written to %s.\n", *out)
	return 0
}

func writeKey(path, key string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("open %s: %w", path, err)
	}
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return fmt.Errorf("chmod %s: %w", path, err)
	}
	if _, err := io.WriteString(f, key+"\n"); err != nil {
		_ = f.Close()
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close %s: %w", path, err)
	}
	return nil
}
