// Package driver defines the contract between the collector and a TV brand.
package driver

import (
	"context"
	"errors"
)

// ErrUnavailable marks a TV that cannot be reached, such as one that is
// switched off. It is an expected state, not a failure.
var ErrUnavailable = errors.New("tv unavailable")

// Driver talks to one TV through the TV's own remote-control interface.
type Driver interface {
	Snapshot(ctx context.Context) (State, error)
	Close() error
}

// State is what a TV reported in one snapshot. A nil field was not reported.
type State struct {
	PowerState    *string
	ScreenOn      *bool
	ForegroundApp *string
	VolumePercent *int
	Muted         *bool
	Model         *string
	Firmware      *string
}
