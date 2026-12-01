package webos_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/giovannirco/tv_exporter/internal/driver"
	"github.com/giovannirco/tv_exporter/internal/driver/webos"
	"github.com/giovannirco/tv_exporter/internal/driver/webos/webostest"
)

func pairOptions(tv *webostest.Server) webos.PairOptions {
	return webos.PairOptions{Host: tv.Host(), Port: tv.Port(), TLS: true, DialTimeout: time.Second}
}

func pair(t *testing.T, opts webos.PairOptions, wait time.Duration) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	return webos.Pair(ctx, opts)
}

func TestPairReturnsTheKeyOnceThePromptIsAccepted(t *testing.T) {
	tv := webostest.NewTLS(t)
	tv.SetPairing(webostest.PairingAccept, 100*time.Millisecond)

	key, err := pair(t, pairOptions(tv), 5*time.Second)
	if err != nil {
		t.Fatalf("Pair: %v", err)
	}

	if key != webostest.NewClientKey {
		t.Errorf("key = %q, want the key the tv handed out", key)
	}
	regs := registrations(tv)
	if len(regs) != 1 {
		t.Fatalf("registrations = %d, want 1", len(regs))
	}
	if _, sent := regs[0].Payload["client-key"]; sent {
		t.Error("pairing registration carries a client-key")
	}
}

func TestPairFailsWhenThePromptIsRejected(t *testing.T) {
	tv := webostest.NewTLS(t)
	tv.SetPairing(webostest.PairingReject, 0)

	_, err := pair(t, pairOptions(tv), 5*time.Second)

	if !errors.Is(err, webos.ErrPairingRejected) {
		t.Fatalf("error = %v, want ErrPairingRejected", err)
	}
}

func TestPairGivesUpWhenNobodyAnswersThePrompt(t *testing.T) {
	tv := webostest.NewTLS(t)
	tv.SetPairing(webostest.PairingIgnore, 0)

	_, err := pair(t, pairOptions(tv), 200*time.Millisecond)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want a deadline error", err)
	}
}

func TestPairFallsBackToTheUnsignedManifest(t *testing.T) {
	tv := webostest.NewTLS(t)
	tv.SetRejectSigned(true)

	key, err := pair(t, pairOptions(tv), 5*time.Second)
	if err != nil {
		t.Fatalf("Pair: %v", err)
	}

	if key != webostest.NewClientKey {
		t.Errorf("key = %q, want the key the tv handed out", key)
	}
}

func TestPairReportsOffTVAsUnavailable(t *testing.T) {
	opts := webos.PairOptions{Host: "127.0.0.1", Port: closedLoopbackPort(t), TLS: true, DialTimeout: time.Second}

	_, err := pair(t, opts, 5*time.Second)

	if !errors.Is(err, driver.ErrUnavailable) {
		t.Fatalf("error = %v, want ErrUnavailable", err)
	}
}
