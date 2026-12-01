// Package webos is the driver for LG webOS TVs, speaking SSAP over a websocket.
package webos

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/giovannirco/tv_exporter/internal/driver"
)

// Options configures a Client.
type Options struct {
	Host           string
	Port           int
	TLS            bool
	ClientKey      string
	DialTimeout    time.Duration
	RequestTimeout time.Duration
	BackoffInitial time.Duration
	BackoffMax     time.Duration
}

// Client keeps one SSAP connection to one TV.
type Client struct {
	opts Options

	mu          sync.Mutex
	conn        *conn
	signed      bool
	keyRejected bool
}

var _ driver.Driver = (*Client)(nil)

// New returns a Client that connects on the first Snapshot.
func New(opts Options) *Client {
	return &Client{opts: opts, signed: true}
}

// Snapshot reads the TV's current state, connecting first if needed.
func (c *Client) Snapshot(ctx context.Context) (driver.State, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	cn, err := c.connection(ctx)
	if err != nil {
		return driver.State{}, err
	}
	return readState(ctx, cn)
}

// Close drops the connection to the TV.
func (c *Client) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn == nil {
		return nil
	}
	err := c.conn.close()
	c.conn = nil
	return err
}

func (c *Client) connection(ctx context.Context) (*conn, error) {
	if c.keyRejected {
		return nil, ErrKeyRejected
	}
	if c.conn != nil && c.conn.alive() {
		return c.conn, nil
	}
	c.conn = nil
	ws, err := dial(ctx, c.opts.Host, c.opts.Port, c.opts.TLS)
	if err != nil {
		return nil, err
	}
	reg := &registration{clientKey: c.opts.ClientKey, signed: c.signed}
	_, err = handshake(ctx, ws, reg)
	c.signed = reg.signed
	if err != nil {
		_ = ws.CloseNow()
		c.keyRejected = errors.Is(err, ErrKeyRejected)
		return nil, fmt.Errorf("connect: %w", err)
	}
	c.conn = startConn(ws)
	return c.conn, nil
}
