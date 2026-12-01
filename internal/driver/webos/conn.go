package webos

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/giovannirco/tv_exporter/internal/driver"
)

const readLimit = 1 << 20

var errConnectionClosed = errors.New("connection closed")

type message struct {
	Type    string          `json:"type"`
	ID      any             `json:"id,omitempty"`
	URI     string          `json:"uri,omitempty"`
	Payload json.RawMessage `json:"payload,omitempty"`
	Error   string          `json:"error,omitempty"`
}

func (m message) id() string {
	if m.ID == nil {
		return ""
	}
	return fmt.Sprint(m.ID)
}

type conn struct {
	ws *websocket.Conn

	mu      sync.Mutex
	pending map[string]chan message
	nextID  int
	done    chan struct{}
	err     error
}

func dial(ctx context.Context, host string, port int, useTLS bool, timeout time.Duration) (*websocket.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	scheme := "ws"
	client := http.DefaultClient
	if useTLS {
		scheme = "wss"
		client = &http.Client{Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		}}
	}
	url := fmt.Sprintf("%s://%s/", scheme, net.JoinHostPort(host, strconv.Itoa(port)))
	ws, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPClient: client})
	if err != nil {
		return nil, fmt.Errorf("%w: dial %s: %w", driver.ErrUnavailable, url, err)
	}
	ws.SetReadLimit(readLimit)
	return ws, nil
}

func writeMessage(ctx context.Context, ws *websocket.Conn, v any) error {
	if err := wsjson.Write(ctx, ws, v); err != nil {
		return fmt.Errorf("send: %w", err)
	}
	return nil
}

func readMessage(ctx context.Context, ws *websocket.Conn) (message, error) {
	var m message
	if err := wsjson.Read(ctx, ws, &m); err != nil {
		return message{}, fmt.Errorf("receive: %w", err)
	}
	return m, nil
}

func startConn(ws *websocket.Conn) *conn {
	c := &conn{ws: ws, pending: map[string]chan message{}, done: make(chan struct{})}
	go c.readLoop()
	return c
}

func (c *conn) readLoop() {
	for {
		m, err := readMessage(context.Background(), c.ws)
		if err != nil {
			c.fail(err)
			return
		}
		c.deliver(m)
	}
}

func (c *conn) deliver(m message) {
	c.mu.Lock()
	ch, ok := c.pending[m.id()]
	delete(c.pending, m.id())
	c.mu.Unlock()
	if ok {
		ch <- m
	}
}

func (c *conn) fail(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return
	}
	c.err = fmt.Errorf("%w: %w", errConnectionClosed, err)
	close(c.done)
}

func (c *conn) alive() bool {
	select {
	case <-c.done:
		return false
	default:
		return true
	}
}

func (c *conn) close() error {
	c.fail(errors.New("closed by client"))
	return c.ws.Close(websocket.StatusNormalClosure, "")
}

func (c *conn) request(ctx context.Context, uri string) (message, error) {
	id, ch := c.register()
	defer c.unregister(id)

	req := map[string]any{"type": "request", "id": id, "uri": "ssap://" + uri, "payload": map[string]any{}}
	if err := writeMessage(ctx, c.ws, req); err != nil {
		return message{}, fmt.Errorf("request %s: %w", uri, err)
	}
	select {
	case m := <-ch:
		return m, nil
	case <-c.done:
		return message{}, fmt.Errorf("request %s: %w", uri, c.closedErr())
	case <-ctx.Done():
		return message{}, fmt.Errorf("request %s: %w", uri, ctx.Err())
	}
}

func (c *conn) register() (string, chan message) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.nextID++
	id := strconv.Itoa(c.nextID)
	ch := make(chan message, 1)
	c.pending[id] = ch
	return id, ch
}

func (c *conn) unregister(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.pending, id)
}

func (c *conn) closedErr() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}
