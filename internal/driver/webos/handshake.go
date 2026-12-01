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

func handshake(ctx context.Context, ws *websocket.Conn, clientKey string) (string, error) {
	if err := hello(ctx, ws); err != nil {
		return "", err
	}
	if err := preRegistrationSystemInfo(ctx, ws); err != nil {
		return "", err
	}
	return register(ctx, ws, clientKey)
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

func register(ctx context.Context, ws *websocket.Conn, clientKey string) (string, error) {
	msg := map[string]any{"type": "register", "id": registerID, "payload": registerPayload(clientKey)}
	if err := writeMessage(ctx, ws, msg); err != nil {
		return "", fmt.Errorf("register: %w", err)
	}
	reply, err := readMessage(ctx, ws)
	if err != nil {
		return "", fmt.Errorf("register: %w", err)
	}
	if reply.Type != "registered" {
		return "", fmt.Errorf("%w: unexpected reply type %q", errRegistration, reply.Type)
	}
	return registeredKey(reply)
}

func registeredKey(reply message) (string, error) {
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
