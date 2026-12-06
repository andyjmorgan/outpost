# Relay telemetry

The Outpost relay exports aggregate connection and traffic metrics over OTLP/HTTP to a configured receiver. Use Datadog or another OpenTelemetry backend to graph them.

## What the numbers mean

| Reading | Measurement |
| --- | --- |
| Connected users | Distinct authenticated accounts with an active client WebSocket on this relay. Multiple tabs or devices count once. An account using two client types contributes once to each type’s gauge. |
| Client sockets | Open client channels to connected devices, grouped as Browser, iOS app, or Other. MCP and unclassified clients appear under Other. |
| Connected devices | Enrolled machines with a current host WebSocket on this relay. Replacing a device's connection keeps the count at one. |
| Registered devices | The device registry count across all accounts, including offline machines. |
| Host control traffic | Text WebSocket messages exchanged between a host and the relay, including heartbeats and replies. |
| Client channel traffic | WebSocket messages for client channels, including handshakes, encrypted transport records and channel closure. |

Traffic is measured at the server. An inbound message counts when read, an outbound message when its write succeeds. A forwarded message has one inbound and one outbound leg. Byte counts cover the WebSocket message body, including Outpost framing. WebSocket, TLS and TCP headers, protocol-level pings, and ordinary HTTP requests are outside these counters. Counters start at relay startup. The metrics backend calculates rates and retains history.

## Native iOS clients

Send the following header on `POST /api/v2/ws-ticket` or on the WebSocket upgrade to `/api/v2/clients/connect` ([relay-mux.md](relay-mux.md)). The ticket carries its category through redemption. An explicit type on the upgrade takes precedence. Only a ticket bought with the Outpost app's own sign-in (the web client's token, which the web, desktop and iOS apps use) carries a category: a socket opened with any other token of the account, such as the one the MCP service forwards, is always Other, whatever header it sends.

```http
X-Outpost-Client: ios
```

In Swift, set the header on the `URLRequest` before passing it to `URLSession`.

```swift
request.setValue("ios", forHTTPHeaderField: "X-Outpost-Client")
```

The web app sends `X-Outpost-Client: browser`, including in Safari on iOS. Older clients with a browser user agent fall back to Browser. All other unlabelled clients fall back to Other. The category is self-reported by the Outpost app and grants no permissions. It does decide whether an open socket holds a phone alert back, which is why no other client may claim one. Only the client category appears in the exported metrics.

## Datadog

Enable the OTLP/HTTP receiver on the Datadog Agent or OpenTelemetry Collector reachable from the Outpost server. This example configures the server to export every 15 seconds.

```sh
OTEL_EXPORTER_OTLP_ENDPOINT=http://datadog-agent.datadog.svc:4318
OTEL_EXPORTER_OTLP_METRICS_PROTOCOL=http/protobuf
OTEL_EXPORTER_OTLP_METRICS_TEMPORALITY_PREFERENCE=delta
OTEL_METRIC_EXPORT_INTERVAL=15000
```

The service name defaults to `outpost`. To supply a full metrics URL, use `OTEL_EXPORTER_OTLP_METRICS_ENDPOINT`, including the `/v1/metrics` path. With both endpoint variables unset, export is off. Use Datadog’s dashboard JSON import to graph the data. The dashboard filters on `service:outpost`. Adjust that filter if you override the service name. [Outpost relay dashboard JSON](datadog-relay-dashboard.json)

| OTel metric | Instrument | Attributes |
| --- | --- | --- |
| `outpost.devices.registered` | Gauge | None |
| `outpost.relay.devices.connected` | Gauge | None |
| `outpost.relay.users.connected` | Gauge | None |
| `outpost.relay.client.users` | Gauge | `client_type` |
| `outpost.relay.client.connections` | Gauge | `client_type` |
| `outpost.relay.websocket.messages` | Counter | `channel`, `direction` |
| `outpost.relay.websocket.bytes` | Counter (bytes) | `channel`, `direction` |

`channel` is `control` or `relay`. `direction` is `in` or `out` at the relay. The dashboard multiplies per-second counter rates by 60. Use the maximum across reporters for the shared device registry. Connected users are deduplicated within each relay process. Summing user gauges across relays can count the same account twice.

## Several relay processes

When the relay runs as more than one process ([relay-ha.md](relay-ha.md)), every process exports its own series. The readings above keep their meaning:

- A client is counted, as a user and as a socket, at the process that holds its machine, wherever the client's own socket is. Summing the gauges over processes counts each socket once.
- A client channel message is counted as a WebSocket message once at each socket it passes: the client's and the machine's. The hop between two processes is not a WebSocket message and is counted separately, below.

| OTel metric | Instrument | Attributes | Meaning |
| --- | --- | --- | --- |
| `outpost.relay.mesh.channels` | Gauge | `kind` | Channels open now to another process. `kind` is `client` (a client whose machine is elsewhere) or `link` (machine to machine). |
| `outpost.relay.mesh.opens` | Counter | `kind`, `result` | Attempts to open one. `result` is `ok` or `failed`. A failure with no restart under way means a process cannot reach another: check the mesh port and its network policy. |
| `outpost.relay.mesh.open.duration` | Histogram (s) | `kind`, `result` | How long opening one took. |
| `outpost.relay.mesh.messages` | Counter | `direction` | Frames carried between processes: `out` to the other process, `in` from it. |
| `outpost.relay.mesh.bytes` | Counter (bytes) | `direction` | The same, in bytes. |
| `outpost.relay.mesh.peers` | Gauge | None | Other processes this one holds a connection to. |
| `outpost.relay.host.closes` | Counter | `reason` | Machine sockets the relay closed. `fenced`: a newer connection of the machine took over (every move counts one). `revoked`: the machine was removed. `restarting`: still here when a drain ran out of time. `silent`: said nothing for 75 seconds. `key_held`: refused, because a live connection holds the machine with another key. |
| `outpost.relay.drain.machines` | Counter | `outcome` | Machines on a process when it was told to stop: `moved` in time, or `closed` at the end. |
| `outpost.relay.drain.clients` | Counter | `outcome` | The same for client sockets on the process, which are asked to move (`relay.relocate`): `moved` if the client closed it in time, `closed` if it was closed at the end. |
| `outpost.relay.draining` | Gauge | None | 1 once the process has been told to stop, else 0. |
| `outpost.relay.alerts.held` | Counter | `outcome` | Alerts that waited for an app to say the person saw them ([contract.md](contract.md#alerts-seen-in-an-app)). `seen`: an app said so, and the phone was left alone. `unseen`: none did in 10 seconds (20 when the wait was for a desktop notification), and the phone was alerted. `answered`: the request was answered while it waited, and nothing was sent. `flushed`: sent because the process was stopping. `unseen` close to `seen` means clients are in use but not reporting: look for a client that can't reach the machine, or `NOTIFY` not crossing between processes. |
| `outpost.relay.alerts.kept` | Counter | `outcome` | Alerts an app said were seen, kept until the request was answered. `answered`: it was, and the phone was left alone. `left`: everyone stopped using Outpost first, and the phone was alerted. `late`: still not answered 15 minutes after it was seen, and the phone was alerted. |
| `outpost.relay.recheck.corrections` | Counter | `kind` | What the 15 second check had to put right because no event had: `fenced`, `revoked` or `directory`. Steadily above zero means events are being lost. |
| `outpost.relay.events.listens` | Counter | None | Times the PostgreSQL event listener started. More than one per process means its connection dropped. |

The mesh series are counted at the process that opened the channel, so their sum over processes counts each channel and frame once. A process flushes its metrics when it exits, so a drain's counts arrive with its last export. The drain also logs one line with the same numbers and how long it took.

What to watch during a restart: `drain.machines` with `outcome:closed` should be zero once every agent understands `host.relocate`; `host.closes` with `reason:fenced` should rise by the number of machines moved and then stop. `fenced` rising steadily with no restart is two copies of one enrolment taking a machine from each other.

The series for clients' sockets and their channels, `outpost.relay.mux.*`, are described in [relay-mux.md](relay-mux.md#telemetry).

[Datadog Agent OTLP setup](https://docs.datadoghq.com/opentelemetry/setup/otlp_ingest_in_the_agent/) · [OTLP metric types in Datadog](https://docs.datadoghq.com/opentelemetry/reference/otlp_metric_types/)
