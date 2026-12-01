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
	backoff     time.Duration
	nextDial    time.Time
}

var _ driver.Driver = (*Client)(nil)

// New returns a Client that connects on the first Snapshot.
func New(opts Options) *Client {
	return &Client{opts: opts, signed: true, backoff: opts.BackoffInitial}
}

// Snapshot reads the TV's current state, connecting first if needed.
func (c *Client) Snapshot(ctx context.Context) (driver.State, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	cn, err := c.connection(ctx)
	if err != nil {
		return driver.State{}, err
	}
	state, err := readState(ctx, cn, c.opts.RequestTimeout)
	if err != nil {
		c.dropConnection()
		return driver.State{}, err
	}
	return state, nil
}

// Close drops the connection to the TV.
func (c *Client) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.dropConnection()
}

func (c *Client) dropConnection() error {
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
	if wait := time.Until(c.nextDial); wait > 0 {
		return nil, fmt.Errorf("%w: backing off, next attempt in %s", driver.ErrUnavailable, wait.Round(time.Millisecond))
	}
	cn, err := c.connect(ctx)
	if err != nil {
		c.scheduleRetry()
		return nil, err
	}
	c.backoff = c.opts.BackoffInitial
	c.conn = cn
	return cn, nil
}

func (c *Client) connect(ctx context.Context) (*conn, error) {
	dialCtx, cancel := context.WithTimeout(ctx, c.opts.DialTimeout)
	defer cancel()
	ws, err := dial(dialCtx, c.opts.Host, c.opts.Port, c.opts.TLS)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", driver.ErrUnavailable, err)
	}

	handshakeCtx, cancel := context.WithTimeout(ctx, c.opts.RequestTimeout)
	defer cancel()
	reg := &registration{clientKey: c.opts.ClientKey, signed: c.signed}
	_, err = handshake(handshakeCtx, ws, reg)
	c.signed = reg.signed
	if err != nil {
		_ = ws.CloseNow()
		c.keyRejected = errors.Is(err, ErrKeyRejected)
		return nil, fmt.Errorf("connect: %w", err)
	}
	return startConn(ws), nil
}

func (c *Client) scheduleRetry() {
	c.nextDial = time.Now().Add(c.backoff)
	c.backoff = min(2*c.backoff, c.opts.BackoffMax)
}
