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

Send the following header on `POST /api/v1/ws-ticket` or on the WebSocket upgrade to `/api/v1/clients/connect`. The ticket carries its category through redemption. An explicit type on the upgrade takes precedence.

```http
X-Outpost-Client: ios
```

In Swift, set the header on the `URLRequest` before passing it to `URLSession`.

```swift
request.setValue("ios", forHTTPHeaderField: "X-Outpost-Client")
```

The web app sends `X-Outpost-Client: browser`, including in Safari on iOS. Older clients with a browser user agent fall back to Browser. All other unlabelled clients fall back to Other. The category is self-reported and grants no permissions. Only the client category appears in the exported metrics.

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

[Datadog Agent OTLP setup](https://docs.datadoghq.com/opentelemetry/setup/otlp_ingest_in_the_agent/) · [OTLP metric types in Datadog](https://docs.datadoghq.com/opentelemetry/reference/otlp_metric_types/)
