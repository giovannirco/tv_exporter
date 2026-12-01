package webos

import (
	"context"
	"fmt"
	"time"
)

// PairOptions configures Pair.
type PairOptions struct {
	Host        string
	Port        int
	TLS         bool
	DialTimeout time.Duration
}

// Pair registers with the TV without a client key, waits until ctx is done
// for the person to accept the prompt on the TV, and returns the new key.
func Pair(ctx context.Context, opts PairOptions) (string, error) {
	ws, err := dial(ctx, opts.Host, opts.Port, opts.TLS, opts.DialTimeout)
	if err != nil {
		return "", err
	}
	defer ws.CloseNow()

	key, err := handshake(ctx, ws, &registration{signed: true, waitForPrompt: true})
	if err != nil {
		return "", fmt.Errorf("pair: %w", err)
	}
	return key, nil
}
