# tv_exporter

A Prometheus exporter for smart TVs that needs no root on the TV and nothing
installed on it. It runs on another machine, talks to each TV through the TV's
own remote-control interface (the same one phone remote apps use), and serves
`/metrics`.

Drivers:

| Driver  | TVs           | Interface                          |
|---------|---------------|------------------------------------|
| `webos` | LG webOS TVs  | SSAP over a websocket, port 3001   |

The metric names are brand-neutral, so a dashboard keeps working when a TV of
another brand is added.

## How it works

- One connection per TV, opened on the first scrape and kept open.
- Every scrape asks each TV for its current state. TVs are queried in
  parallel, and each one has a time limit (`--snapshot-timeout`, 5 s by
  default), so a dead TV cannot stall the scrape.
- A TV that is switched off or unreachable is a normal state: `tv_up` is 0,
  nothing crashes, and `tv_snapshot_errors_total` does not move.
- When the connection drops, the next scrape reconnects. A failed connect
  backs off, from 1 s doubling up to 1 min, so an off TV is not dialled on
  every scrape.
- A metric whose value the TV did not report is left out rather than reported
  as 0.

## Pairing

The TV must accept the exporter once. Run `pair` on a machine that can reach
the TV, with the TV switched on:

```sh
tv_exporter pair --host 192.0.2.10 --out /etc/tv_exporter/living-room.key
```

A prompt appears on the TV; accept it with the remote within 60 s. The client
key is written to `--out` with mode 0600 and is never printed. Treat the file
as a secret: see [Permissions](#permissions) for what its holder can do.

`pair` uses `wss://` on `--port` (3001 by default).

If the TV later forgets the key (factory reset, or the pairing was removed on
the TV), it answers the exporter with a new pairing prompt. The exporter then
stops talking to that TV, so the prompt does not reappear on every scrape, and
logs `client key rejected by the tv, pair again`. Pair again and restart the
exporter.

## Permissions

The exporter asks the TV for the smallest set of permissions that still
returns every metric:

| Permission                                   | Needed for                          |
|----------------------------------------------|-------------------------------------|
| `READ_POWER_STATE`, `CONTROL_POWER`          | `tv_power_state`, `tv_screen_on`    |
| `CONTROL_AUDIO`                              | `tv_volume_percent`, `tv_muted`     |
| `READ_RUNNING_APPS`, `READ_APP_STATUS`       | `tv_foreground_app_info`            |
| `READ_UPDATE_INFO`                           | the `firmware` label                |
| `READ_INSTALLED_APPS`, `READ_NETWORK_STATE`, `READ_SETTINGS`, `READ_TV_CURRENT_TIME` | reserved for future read-only metrics |

webOS has no read-only permission for volume or power state, so the key can
also change the volume and switch the TV off. It cannot type text, move the
pointer, launch or close apps, change settings or show notifications. The
exporter itself only sends read requests.

Measured on an LG C1 (webOS 6): with read permissions alone the TV refuses
the power state, volume and mute requests. It also refuses
`getCurrentSWInformation` to any client that does not present LG's signed
manifest, so the `firmware` label is empty on that TV.

## Configuration

```sh
tv_exporter --config /etc/tv_exporter/config.yaml
```

```yaml
listen: ":9805"

tvs:
  - name: living-room
    driver: webos
    host: 192.0.2.10
    port: 3001
    tls: true
    client_key_file: /etc/tv_exporter/living-room.key
```

| Key                     | Required | Default  | Meaning                                         |
|-------------------------|----------|----------|-------------------------------------------------|
| `listen`                | no       | `:9805`  | Address the HTTP server listens on              |
| `tvs[].name`            | yes      |          | Unique name, the `tv` label on every metric     |
| `tvs[].driver`          | yes      |          | `webos`                                         |
| `tvs[].host`            | yes      |          | TV address                                      |
| `tvs[].port`            | no       | `3001`   | TV port                                         |
| `tvs[].tls`             | no       | `true`   | `wss://` when true, `ws://` when false          |
| `tvs[].client_key_file` | yes      |          | File written by `pair`                          |

The config is checked at start: an unknown driver, a missing host, a duplicate
name, an unknown key, or an unreadable or empty key file stops the exporter
with a message and a non-zero exit code.

Some older webOS firmware only answers plain `ws://` on port 3000; set
`port: 3000` and `tls: false` for those. The exporter does not fall back on
its own.

Flags:

| Flag                 | Default | Meaning                                  |
|----------------------|---------|------------------------------------------|
| `--config`           |         | Config file (required)                   |
| `--snapshot-timeout` | `5s`    | Time limit for one TV during a scrape    |

## Metrics

Every metric carries `tv`, the configured name.

| Metric                            | Type    | Labels                          | Meaning                                                     |
|-----------------------------------|---------|---------------------------------|-------------------------------------------------------------|
| `tv_up`                           | gauge   |                                 | 1 when the last snapshot succeeded                          |
| `tv_info`                         | gauge   | `driver`, `model`, `firmware`   | Always 1; empty label when the TV did not report it         |
| `tv_power_state`                  | gauge   | `state`                         | Always 1, for the state the TV reports                      |
| `tv_screen_on`                    | gauge   |                                 | 1 when the screen is on                                     |
| `tv_foreground_app_info`          | gauge   | `app`                           | Always 1, for the app in the foreground                     |
| `tv_volume_percent`               | gauge   |                                 | Volume, 0 to 100                                            |
| `tv_muted`                        | gauge   |                                 | 1 when muted                                                |
| `tv_last_seen_timestamp_seconds`  | gauge   |                                 | Unix time of the last successful snapshot                   |
| `tv_snapshot_duration_seconds`    | gauge   |                                 | Time the last snapshot took                                 |
| `tv_snapshot_errors_total`        | counter |                                 | Failed snapshots, not counting an unreachable TV            |

Only `tv_up`, `tv_snapshot_duration_seconds`, `tv_snapshot_errors_total` and
(once the TV has been seen) `tv_last_seen_timestamp_seconds` are present while
a TV is down.

On webOS, `state` is the TV's own power state string, for example `Active`,
`Screen Off`, `Active Standby`, `Suspend` or `Power Off`.
`tv_screen_on` is 0 for `Screen Off`, `Active Standby`, `Suspend` and
`Power Off`. `app` is the webOS app id, for example `com.webos.app.hdmi1`.

Example:

```
tv_up{tv="living-room"} 1
tv_info{driver="webos",firmware="03.20.70",model="OLED55C1",tv="living-room"} 1
tv_power_state{state="Active",tv="living-room"} 1
tv_screen_on{tv="living-room"} 1
tv_foreground_app_info{app="com.webos.app.hdmi1",tv="living-room"} 1
tv_volume_percent{tv="living-room"} 10
tv_muted{tv="living-room"} 0
```

## Docker

Images for amd64 and arm64 are published at
`ghcr.io/giovannirco/tv_exporter`: `latest` follows `main`, releases carry
their version (`0.1.0`).

```sh
docker build -t tv_exporter .
docker run --rm -it -v /etc/tv_exporter:/etc/tv_exporter tv_exporter \
  pair --host 192.0.2.10 --out /etc/tv_exporter/living-room.key
docker run -d -p 9805:9805 -v /etc/tv_exporter:/etc/tv_exporter:ro tv_exporter
```

The image is distroless and runs as a non-root user; the key file must be
readable by uid 65532.

## Security

- LG TVs present a self-signed certificate on port 3001 that no CA vouches
  for. The `webos` driver therefore does not verify the TV's certificate.
  The connection is encrypted, but someone able to intercept traffic on your
  network could impersonate the TV and read the client key. Keep TVs and the
  exporter on a network you trust.
- The client key grants remote control of the TV. The exporter only reads
  state, but the key itself is not limited to reading: keep the key file at
  mode 0600 and out of version control.
- `/metrics` has no authentication. It reveals what is on screen; expose it
  only where that is acceptable.

## Adding a driver

1. Create `internal/driver/<name>` with a type that implements
   `driver.Driver`:

   ```go
   type Driver interface {
       Snapshot(ctx context.Context) (State, error)
       Close() error
   }
   ```

   `Snapshot` must respect `ctx`, keep its connection between calls, leave
   fields of `driver.State` nil when the TV did not report them, and wrap
   `driver.ErrUnavailable` when the TV cannot be reached.
2. Test it against an in-process fake of the TV's protocol, like
   `internal/driver/webos/webostest`.
3. Register a factory in the `drivers` map in `cmd/tv_exporter/serve.go`. The
   config accepts the new name from then on.

## Protocol sources

The SSAP message flow, the permission names, the request URIs and the reply
shapes follow
[aiowebostv](https://github.com/home-assistant-libs/aiowebostv) (Apache-2.0),
the library behind Home Assistant's LG webOS integration: `handshake.py`,
`endpoints.py`, `webos_client.py` and `tests/conftest.py`. The `firmware`
label is `major_ver.minor_ver` from `getCurrentSWInformation`, as Home
Assistant's integration builds it.

## Tested on

| TV                         | Result                                                                 |
|----------------------------|------------------------------------------------------------------------|
| LG OLED C1, webOS 6 (2021) | Pairing, every metric except the `firmware` label, power-off and return |

Power states seen on that TV: `Active`, `Screen Saver`, and `Active Standby`
for a few seconds after power-off. After that the TV closes its port and the
exporter reports `tv_up 0` until the TV is back; it reconnects on its own.

## License

MIT
