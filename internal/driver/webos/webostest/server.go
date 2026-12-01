// Package webostest provides an in-process fake LG webOS TV that speaks SSAP
// over a websocket, for tests.
package webostest

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

const (
	// ClientKey is the key the fake TV accepts.
	ClientKey = "valid-client-key"
	// NewClientKey is the key the fake TV hands out after a pairing prompt.
	NewClientKey = "new-client-key"

	notFound   = "404 no such service or method"
	bootError  = "400 prevent registering your device with TV"
	signedErr  = "403 Pairing rejected: blacklisted certificate detected"
	deniedErr  = "403 User denied access"
	uriPrefix  = "ssap://"
	helloReply = "hello"
)

// Pairing is how the fake user answers the pairing prompt.
type Pairing int

const (
	// PairingAccept accepts the prompt and hands out NewClientKey.
	PairingAccept Pairing = iota
	// PairingReject rejects the prompt.
	PairingReject
	// PairingIgnore never answers the prompt.
	PairingIgnore
)

// Message is one frame the fake TV received.
type Message struct {
	Type    string         `json:"type"`
	ID      any            `json:"id"`
	URI     string         `json:"uri"`
	Payload map[string]any `json:"payload"`
}

// Server is a fake webOS TV.
type Server struct {
	srv *httptest.Server

	mu           sync.Mutex
	responses    map[string]map[string]any
	pairing      Pairing
	pairingDelay time.Duration
	rejectSigned bool
	booting      bool
	frozen       bool
	released     chan struct{}
	received     []Message
	connections  int
	active       map[*websocket.Conn]bool
}

// DefaultResponses returns the payloads the fake TV answers with, keyed by
// URI without the ssap:// prefix.
func DefaultResponses() map[string]map[string]any {
	return map[string]map[string]any{
		"system/getSystemInfo":                              {"modelName": "OLED55C1", "returnValue": true},
		"com.webos.service.update/getCurrentSWInformation":  {"product_name": "webOSTV 6.0", "major_ver": "03", "minor_ver": "20.70", "returnValue": true},
		"com.webos.service.tvpower/power/getPowerState":     {"state": "Active", "returnValue": true},
		"com.webos.applicationManager/getForegroundAppInfo": {"appId": "com.webos.app.hdmi1", "returnValue": true},
		"audio/getStatus":                                   {"mute": false, "returnValue": true},
		"audio/getVolume":                                   {"volumeStatus": map[string]any{"volume": 10}, "returnValue": true},
	}
}

// NewTLS starts a fake TV serving wss:// with a self-signed certificate.
func NewTLS(t testing.TB) *Server {
	s := newServer()
	s.srv = httptest.NewTLSServer(http.HandlerFunc(s.handle))
	t.Cleanup(s.Close)
	return s
}

// New starts a fake TV serving plain ws://.
func New(t testing.TB) *Server {
	s := newServer()
	s.srv = httptest.NewServer(http.HandlerFunc(s.handle))
	t.Cleanup(s.Close)
	return s
}

func newServer() *Server {
	return &Server{responses: DefaultResponses(), active: map[*websocket.Conn]bool{}, released: make(chan struct{})}
}

// Host returns the address the fake TV listens on.
func (s *Server) Host() string {
	host, _, _ := net.SplitHostPort(s.srv.Listener.Addr().String())
	return host
}

// Port returns the port the fake TV listens on.
func (s *Server) Port() int {
	_, port, _ := net.SplitHostPort(s.srv.Listener.Addr().String())
	n, _ := strconv.Atoi(port)
	return n
}

// Close stops the fake TV.
func (s *Server) Close() {
	close(s.released)
	s.DropConnections()
	s.srv.Close()
}

// SetResponse sets the payload for a URI. A nil payload makes the TV answer
// with a 404 error; DeleteResponse makes it never answer.
func (s *Server) SetResponse(uri string, payload map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.responses[uri] = payload
}

// DeleteResponse makes the TV never answer requests for a URI.
func (s *Server) DeleteResponse(uri string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.responses, uri)
}

// SetPairing sets how and when the fake user answers the pairing prompt.
func (s *Server) SetPairing(p Pairing, delay time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pairing = p
	s.pairingDelay = delay
}

// SetRejectSigned makes the TV reject a signed manifest, like newer firmware.
func (s *Server) SetRejectSigned(reject bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rejectSigned = reject
}

// SetBooting makes the TV reject every registration, like a TV still booting.
func (s *Server) SetBooting(booting bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.booting = booting
}

// SetFrozen makes the TV stop reading and answering once it gets a request,
// like a TV that hangs with the connection open.
func (s *Server) SetFrozen(frozen bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.frozen = frozen
}

// Connections returns how many websocket connections the TV accepted.
func (s *Server) Connections() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.connections
}

// Received returns every frame the TV received, in order.
func (s *Server) Received() []Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Message(nil), s.received...)
}

// DropConnections closes every open websocket connection.
func (s *Server) DropConnections() {
	s.mu.Lock()
	conns := make([]*websocket.Conn, 0, len(s.active))
	for c := range s.active {
		conns = append(conns, c)
	}
	s.mu.Unlock()
	for _, c := range conns {
		_ = c.CloseNow()
	}
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	s.track(conn, true)
	defer s.track(conn, false)
	defer conn.CloseNow()

	ctx := r.Context()
	for {
		var msg Message
		if err := wsjson.Read(ctx, conn, &msg); err != nil {
			return
		}
		s.record(msg)
		if err := s.respond(ctx, conn, msg); err != nil {
			return
		}
	}
}

func (s *Server) track(conn *websocket.Conn, open bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !open {
		delete(s.active, conn)
		return
	}
	s.active[conn] = true
	s.connections++
}

func (s *Server) record(msg Message) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.received = append(s.received, msg)
}

func (s *Server) respond(ctx context.Context, conn *websocket.Conn, msg Message) error {
	switch msg.Type {
	case "hello":
		return send(ctx, conn, map[string]any{"type": helloReply, "id": msg.ID, "payload": map[string]any{"deviceOS": "webOS"}})
	case "register":
		return s.register(ctx, conn, msg)
	case "request":
		return s.request(ctx, conn, msg)
	}
	return nil
}

func (s *Server) register(ctx context.Context, conn *websocket.Conn, msg Message) error {
	s.mu.Lock()
	booting, rejectSigned, pairing, delay := s.booting, s.rejectSigned, s.pairing, s.pairingDelay
	s.mu.Unlock()

	manifest, _ := msg.Payload["manifest"].(map[string]any)
	_, signed := manifest["signatures"]
	switch {
	case booting:
		return sendError(ctx, conn, msg.ID, bootError)
	case rejectSigned && signed:
		return sendError(ctx, conn, msg.ID, signedErr)
	case msg.Payload["client-key"] == ClientKey:
		return send(ctx, conn, map[string]any{"type": "registered", "id": msg.ID, "payload": map[string]any{"client-key": ClientKey}})
	}

	if err := send(ctx, conn, map[string]any{"type": "response", "id": msg.ID, "payload": map[string]any{"pairingType": "PROMPT"}}); err != nil {
		return err
	}
	return s.answerPrompt(ctx, conn, msg.ID, pairing, delay)
}

func (s *Server) answerPrompt(ctx context.Context, conn *websocket.Conn, id any, pairing Pairing, delay time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(delay):
	}
	switch pairing {
	case PairingAccept:
		return send(ctx, conn, map[string]any{"type": "registered", "id": id, "payload": map[string]any{"client-key": NewClientKey}})
	case PairingReject:
		return sendError(ctx, conn, id, deniedErr)
	}
	return nil
}

func (s *Server) request(ctx context.Context, conn *websocket.Conn, msg Message) error {
	uri := strings.TrimPrefix(msg.URI, uriPrefix)
	s.mu.Lock()
	payload, ok := s.responses[uri]
	frozen := s.frozen
	s.mu.Unlock()
	if frozen {
		<-s.released
		return errors.New("frozen")
	}
	switch {
	case !ok:
		return nil
	case payload == nil:
		return sendError(ctx, conn, msg.ID, notFound)
	}
	return send(ctx, conn, map[string]any{"type": "response", "id": msg.ID, "payload": payload})
}

func sendError(ctx context.Context, conn *websocket.Conn, id any, text string) error {
	return send(ctx, conn, map[string]any{"type": "error", "id": id, "error": text, "payload": map[string]any{}})
}

func send(ctx context.Context, conn *websocket.Conn, v map[string]any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return conn.Write(ctx, websocket.MessageText, data)
}
