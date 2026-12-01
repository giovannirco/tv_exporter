package webos

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/coder/websocket"
)

const registerID = "register_0"

var errRegistration = errors.New("registration failed")

// ErrKeyRejected means the TV asked for pairing instead of accepting the
// configured client key. The client does not retry: each try would show a
// pairing prompt on the screen.
var ErrKeyRejected = errors.New("client key rejected by the tv, pair again")

// ErrPairingRejected means the person declined the pairing prompt on the TV.
var ErrPairingRejected = errors.New("pairing rejected on the tv")

type registration struct {
	clientKey     string
	signed        bool
	waitForPrompt bool
}

func handshake(ctx context.Context, ws *websocket.Conn, reg *registration) (string, error) {
	if err := hello(ctx, ws); err != nil {
		return "", err
	}
	if err := preRegistrationSystemInfo(ctx, ws); err != nil {
		return "", err
	}
	return register(ctx, ws, reg)
}

func hello(ctx context.Context, ws *websocket.Conn) error {
	if err := writeMessage(ctx, ws, map[string]any{"type": "hello", "id": "hello", "payload": map[string]any{}}); err != nil {
		return fmt.Errorf("hello: %w", err)
	}
	reply, err := readMessage(ctx, ws)
	if err != nil {
		return fmt.Errorf("hello: %w", err)
	}
	if reply.Type != "hello" {
		return fmt.Errorf("hello: unexpected reply type %q", reply.Type)
	}
	return nil
}

func preRegistrationSystemInfo(ctx context.Context, ws *websocket.Conn) error {
	req := map[string]any{"type": "request", "id": "get_sys_info", "uri": "ssap://" + uriSystemInfo, "payload": map[string]any{}}
	if err := writeMessage(ctx, ws, req); err != nil {
		return fmt.Errorf("system info: %w", err)
	}
	if _, err := readMessage(ctx, ws); err != nil {
		return fmt.Errorf("system info: %w", err)
	}
	return nil
}

func register(ctx context.Context, ws *websocket.Conn, reg *registration) (string, error) {
	reply, err := sendRegister(ctx, ws, reg.clientKey, reg.signed)
	if err != nil {
		return "", err
	}
	if reply.Type == "error" && reg.signed {
		reply, err = retryUnsigned(ctx, ws, reg)
		if err != nil {
			return "", err
		}
	}
	if reply.Type == "error" {
		return "", fmt.Errorf("%w: %s", errRegistration, reply.Error)
	}
	if isPairingPrompt(reply) {
		return awaitPrompt(ctx, ws, reg)
	}
	return registeredKey(reply)
}

func retryUnsigned(ctx context.Context, ws *websocket.Conn, reg *registration) (message, error) {
	reply, err := sendRegister(ctx, ws, reg.clientKey, false)
	if err != nil {
		return message{}, err
	}
	if reply.Type != "error" {
		reg.signed = false
	}
	return reply, nil
}

func sendRegister(ctx context.Context, ws *websocket.Conn, clientKey string, signed bool) (message, error) {
	msg := map[string]any{"type": "register", "id": registerID, "payload": registerPayload(clientKey, signed)}
	if err := writeMessage(ctx, ws, msg); err != nil {
		return message{}, fmt.Errorf("register: %w", err)
	}
	reply, err := readMessage(ctx, ws)
	if err != nil {
		return message{}, fmt.Errorf("register: %w", err)
	}
	return reply, nil
}

func isPairingPrompt(reply message) bool {
	if reply.Type != "response" {
		return false
	}
	var payload struct {
		PairingType string `json:"pairingType"`
	}
	return json.Unmarshal(reply.Payload, &payload) == nil && payload.PairingType == "PROMPT"
}

func awaitPrompt(ctx context.Context, ws *websocket.Conn, reg *registration) (string, error) {
	if !reg.waitForPrompt {
		return "", ErrKeyRejected
	}
	reply, err := readMessage(ctx, ws)
	if err != nil {
		return "", fmt.Errorf("waiting for the pairing prompt: %w", err)
	}
	if reply.Type == "error" {
		return "", fmt.Errorf("%w: %s", ErrPairingRejected, reply.Error)
	}
	return registeredKey(reply)
}

func registeredKey(reply message) (string, error) {
	if reply.Type != "registered" {
		return "", fmt.Errorf("%w: unexpected reply type %q", errRegistration, reply.Type)
	}
	var payload struct {
		ClientKey string `json:"client-key"`
	}
	if err := json.Unmarshal(reply.Payload, &payload); err != nil {
		return "", fmt.Errorf("%w: malformed registered payload", errRegistration)
	}
	if payload.ClientKey == "" {
		return "", fmt.Errorf("%w: tv sent no client key", errRegistration)
	}
	return payload.ClientKey, nil
}
