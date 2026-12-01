package webos

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/giovannirco/tv_exporter/internal/driver"
)

const (
	uriPowerState    = "com.webos.service.tvpower/power/getPowerState"
	uriForegroundApp = "com.webos.applicationManager/getForegroundAppInfo"
	uriVolume        = "audio/getVolume"
	uriAudioStatus   = "audio/getStatus"
	uriSoftwareInfo  = "com.webos.service.update/getCurrentSWInformation"
	uriSystemInfo    = "system/getSystemInfo"
)

var (
	errTVReply = errors.New("tv replied with an error")

	powerStatesOff = []string{"Power Off", "Suspend", "Active Standby"}
)

func readState(ctx context.Context, c *conn, requestTimeout time.Duration) (driver.State, error) {
	var s driver.State
	readers := []func(context.Context, *conn, *driver.State) error{
		readPower, readForegroundApp, readVolume, readMute, readSoftware, readSystem,
	}
	for _, read := range readers {
		if err := readWithTimeout(ctx, c, &s, requestTimeout, read); err != nil {
			return driver.State{}, err
		}
	}
	return s, nil
}

func readWithTimeout(ctx context.Context, c *conn, s *driver.State, timeout time.Duration, read func(context.Context, *conn, *driver.State) error) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return read(ctx, c, s)
}

func query[T any](ctx context.Context, c *conn, uri string) (*T, error) {
	reply, err := c.request(ctx, uri)
	if err != nil {
		return nil, err
	}
	payload, err := parseReply[T](reply)
	if errors.Is(err, errTVReply) {
		slog.Debug("webos field not reported", "uri", uri, "err", err)
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("request %s: %w", uri, err)
	}
	return payload, nil
}

func parseReply[T any](reply message) (*T, error) {
	if reply.Type == "error" {
		return nil, fmt.Errorf("%w: %s", errTVReply, reply.Error)
	}
	var status struct {
		ReturnValue *bool `json:"returnValue"`
	}
	if err := json.Unmarshal(reply.Payload, &status); err != nil {
		return nil, fmt.Errorf("malformed reply: %w", err)
	}
	if status.ReturnValue != nil && !*status.ReturnValue {
		return nil, fmt.Errorf("%w: returnValue false", errTVReply)
	}
	var payload T
	if err := json.Unmarshal(reply.Payload, &payload); err != nil {
		return nil, fmt.Errorf("malformed reply: %w", err)
	}
	return &payload, nil
}

func readPower(ctx context.Context, c *conn, s *driver.State) error {
	p, err := query[struct {
		State string `json:"state"`
	}](ctx, c, uriPowerState)
	if err != nil || p == nil || p.State == "" {
		return err
	}
	on := !slices.Contains(powerStatesOff, p.State)
	screenOn := on && p.State != "Screen Off"
	s.PowerState = &p.State
	s.ScreenOn = &screenOn
	return nil
}

func readForegroundApp(ctx context.Context, c *conn, s *driver.State) error {
	p, err := query[struct {
		AppID string `json:"appId"`
	}](ctx, c, uriForegroundApp)
	if err != nil || p == nil || p.AppID == "" {
		return err
	}
	s.ForegroundApp = &p.AppID
	return nil
}

func readVolume(ctx context.Context, c *conn, s *driver.State) error {
	p, err := query[struct {
		Volume       *int `json:"volume"`
		VolumeStatus *struct {
			Volume *int `json:"volume"`
		} `json:"volumeStatus"`
	}](ctx, c, uriVolume)
	if err != nil || p == nil {
		return err
	}
	s.VolumePercent = p.Volume
	if p.VolumeStatus != nil {
		s.VolumePercent = p.VolumeStatus.Volume
	}
	return nil
}

func readMute(ctx context.Context, c *conn, s *driver.State) error {
	p, err := query[struct {
		Mute *bool `json:"mute"`
	}](ctx, c, uriAudioStatus)
	if err != nil || p == nil {
		return err
	}
	s.Muted = p.Mute
	return nil
}

func readSoftware(ctx context.Context, c *conn, s *driver.State) error {
	p, err := query[struct {
		Major string `json:"major_ver"`
		Minor string `json:"minor_ver"`
	}](ctx, c, uriSoftwareInfo)
	if err != nil || p == nil || p.Major == "" || p.Minor == "" {
		return err
	}
	firmware := p.Major + "." + p.Minor
	s.Firmware = &firmware
	return nil
}

func readSystem(ctx context.Context, c *conn, s *driver.State) error {
	p, err := query[struct {
		ModelName string `json:"modelName"`
	}](ctx, c, uriSystemInfo)
	if err != nil || p == nil || p.ModelName == "" {
		return err
	}
	s.Model = &p.ModelName
	return nil
}
