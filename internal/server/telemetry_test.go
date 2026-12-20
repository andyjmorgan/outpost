package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"
	collector "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	metrics "go.opentelemetry.io/proto/otlp/metrics/v1"
	"google.golang.org/protobuf/proto"

	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

func TestOTLPRelayMetricsAcrossClientSockets(t *testing.T) {
	s := &Server{Auth: tokenAuth{}, Devices: &MemoryStore{}}
	collect := captureOTLP(t, s)
	h := harness{t, httptest.NewServer(s.Handler())}
	defer h.srv.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	for _, d := range []Device{{ID: "one", Owner: "alice"}, {ID: "two", Owner: "alice"}, {ID: "offline", Owner: "bob"}} {
		if err := s.Devices.Enrol(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	ping := []byte(`{"jsonrpc":"2.0","id":1,"method":"host.ping"}`)
	checkHost := func(id string) *websocket.Conn {
		host, code := h.host("host:alice", id)
		if code != 101 {
			t.Fatal(code)
		}
		if err := host.Write(ctx, websocket.MessageText, ping); err != nil {
			t.Fatal(err)
		}
		if _, _, err := readHost(ctx, host); err != nil {
			t.Fatal(err)
		}
		return host
	}
	host := checkHost("one")
	checkHost("two")
	// client opens a socket of its own and dials the machine on it.
	client := func(id, ticketType, upgradeType string) *oneChannel {
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, h.srv.URL+sc.TicketPath, nil)
		req.Header.Set("Authorization", "Bearer web:alice")
		req.Header.Set("X-Outpost-Client", ticketType)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var pass struct{ Ticket string }
		if err := json.NewDecoder(res.Body).Decode(&pass); err != nil {
			t.Fatal(err)
		}
		hdr := http.Header{}
		if upgradeType != "" {
			hdr.Set("X-Outpost-Client", upgradeType)
		}
		cli, code := dialOne(t, h.srv.URL, pass.Ticket, id, hdr)
		if cli == nil {
			t.Fatal(code)
		}
		return cli
	}
	browser := client("one", "browser", "")
	client("two", "browser", "")
	ios := client("two", "", "ios")
	clientSend(t, browser, 3, "\x2a")
	_, envelope, err := readHost(ctx, host)
	if err != nil {
		t.Fatal(err)
	}
	if err := host.Write(ctx, websocket.MessageBinary, envelope); err != nil {
		t.Fatal(err)
	}
	if k, b := clientFrame(t, browser); k != 3 || !bytes.Equal(b, []byte{42}) {
		t.Fatalf("relay echo %d %x", k, b)
	}

	// Dial can return before the relay has attached the socket. Sample the same
	// OTLP stream a collector receives until both the connection and echo appear.
	users := series{name: "outpost.relay.users.connected"}
	devices := series{name: "outpost.relay.devices.connected"}
	registered := series{name: "outpost.devices.registered"}
	browserSockets := series{name: "outpost.relay.client.connections", client: "browser"}
	iosSockets := series{name: "outpost.relay.client.connections", client: "ios"}
	relayOut := series{name: "outpost.relay.websocket.messages", channel: "relay", direction: "out"}
	wait := func(match func(map[series]int64) bool) map[series]int64 {
		t.Helper()
		for {
			values := collect(ctx)
			if match(values) {
				return values
			}
			select {
			case <-ctx.Done():
				t.Fatalf("unexpected OTLP metrics: %v", values)
			case <-time.After(5 * time.Millisecond):
			}
		}
	}
	// Control out: each machine's pong and the host.prove the server asks on connect, and the
	// relay.hello on each client's socket.
	controlOut := series{name: "outpost.relay.websocket.messages", channel: "control", direction: "out"}
	values := wait(func(v map[series]int64) bool {
		return v[iosSockets] == 1 && v[browserSockets] == 2 && v[relayOut] == 2 && v[controlOut] == 7
	})
	// Relay in: the three dials (4+1+14 bytes each), the client's frame (4+2) and the machine's
	// (4+2). Relay out: the client's frame to the machine (4+2) and the machine's to the client,
	// counted without its channel number (2), as a machine's channel's frames are.
	dial := int64(5 + len(`{"host":"one"}`))
	for key, want := range map[series]int64{
		users: 1, devices: 2, registered: 3, browserSockets: 2, iosSockets: 1,
		{name: "outpost.relay.client.users", client: "browser"}:                         1,
		{name: "outpost.relay.client.users", client: "ios"}:                             1,
		{name: "outpost.relay.client.connections", client: "other"}:                     0,
		{name: "outpost.relay.websocket.messages", channel: "control", direction: "in"}: 2,
		controlOut: 7,
		{name: "outpost.relay.websocket.messages", channel: "relay", direction: "in"}: 5,
		{name: "outpost.relay.websocket.bytes", channel: "control", direction: "in"}:  int64(2 * len(ping)),
		{name: "outpost.relay.websocket.bytes", channel: "relay", direction: "in"}:    3*dial + 6 + 6,
		{name: "outpost.relay.websocket.bytes", channel: "relay", direction: "out"}:   8,
	} {
		if got, ok := values[key]; !ok || got != want {
			t.Errorf("%+v: got %d (present=%t), want %d", key, got, ok, want)
		}
	}
	// What the relay holds for those who have not taken it yet: nothing now, and no limit passed.
	for _, key := range []series{
		{name: "outpost.relay.held.bytes", label: "queue=client "},
		{name: "outpost.relay.held.bytes", label: "queue=machine "},
		{name: "outpost.relay.held.bytes", label: "queue=link "},
		{name: "outpost.relay.held.over", label: "limit=account outcome=closed "},
		{name: "outpost.relay.held.over", label: "limit=account outcome=logged "},
		{name: "outpost.relay.held.over", label: "limit=process outcome=closed "},
		{name: "outpost.relay.held.over", label: "limit=process outcome=logged "},
	} {
		if got, ok := values[key]; !ok || got != 0 {
			t.Errorf("%+v: got %d (present=%t), want 0", key, got, ok)
		}
	}
	for _, scope := range []string{"process", "account"} {
		if _, ok := values[series{name: "outpost.relay.held.peak", label: "scope=" + scope + " "}]; !ok {
			t.Errorf("no outpost.relay.held.peak for the %s", scope)
		}
	}
	_ = ios.ws.CloseNow()
	_ = host.CloseNow()
	values = wait(func(v map[series]int64) bool { return v[devices] == 1 && v[iosSockets] == 0 })
	if values[users] != 1 || values[browserSockets] != 1 {
		t.Fatal(values)
	}
}

func TestTelemetryClientType(t *testing.T) {
	for _, tc := range []struct{ header, ticketType, ua, want string }{
		{"", "ios", "CFNetwork", "ios"},
		{"ios", "other", "", "ios"},
		{"", "", "Mozilla/5.0 (iPhone) Safari/604.1", "browser"},
		{"browser", "", "", "browser"},
		{"", "", "Go-http-client/1.1", "other"},
		{"arbitrary-client-name", "", "", "other"},
	} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.Header.Set("X-Outpost-Client", tc.header)
		r.Header.Set("User-Agent", tc.ua)
		if got := classifyClient(r, tc.ticketType); got != tc.want {
			t.Errorf("classifyClient(%+v) = %q", tc, got)
		}
	}
}

type series struct{ name, client, channel, direction, label string }

// captureOTLP starts the production exporter against a local receiver.
func captureOTLP(t *testing.T, s *Server) func(context.Context) map[series]int64 {
	t.Helper()
	received := make(chan *collector.ExportMetricsServiceRequest, 2)
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/metrics" {
			t.Errorf("path %q", r.URL.Path)
		}
		b, err := io.ReadAll(r.Body)
		var data collector.ExportMetricsServiceRequest
		if err != nil || proto.Unmarshal(b, &data) != nil {
			t.Errorf("invalid OTLP payload")
		}
		received <- &data
		w.Header().Set("Content-Type", "application/x-protobuf")
	}))
	t.Cleanup(endpoint.Close)
	t.Setenv("OTEL_SDK_DISABLED", "false")
	t.Setenv("OTEL_METRICS_EXPORTER", "otlp")
	t.Setenv("OTEL_METRIC_EXPORT_INTERVAL", "3600000")
	t.Setenv("OTEL_EXPORTER_OTLP_METRICS_PROTOCOL", "http/protobuf")
	t.Setenv("OTEL_EXPORTER_OTLP_METRICS_ENDPOINT", endpoint.URL+"/v1/metrics")
	t.Setenv("OTEL_EXPORTER_OTLP_METRICS_TEMPORALITY_PREFERENCE", "cumulative")
	t.Setenv("OTEL_EXPORTER_OTLP_METRICS_COMPRESSION", "none")
	provider, err := s.StartMetricExport(t.Context(), "test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := provider.Shutdown(ctx); err != nil {
			t.Error(err)
		}
	})
	return func(ctx context.Context) map[series]int64 {
		t.Helper()
		if err := provider.ForceFlush(ctx); err != nil {
			t.Fatal(err)
		}
		var report *collector.ExportMetricsServiceRequest
		select {
		case report = <-received:
		case <-ctx.Done():
			t.Fatal("no OTLP report", ctx.Err())
		}
		values := make(map[series]int64)
		for _, resource := range report.ResourceMetrics {
			for _, scope := range resource.ScopeMetrics {
				for _, m := range scope.Metrics {
					var points []*metrics.NumberDataPoint
					switch data := m.Data.(type) {
					case *metrics.Metric_Gauge:
						points = data.Gauge.DataPoints
					case *metrics.Metric_Sum:
						points = data.Sum.DataPoints
					case *metrics.Metric_Histogram:
						// Kept as how many were recorded, under the name alone.
						for _, p := range data.Histogram.DataPoints {
							values[series{name: m.Name}] += int64(p.Count)
						}
						continue
					default:
						t.Fatalf("unexpected metric type for %s", m.Name)
					}
					for _, p := range points {
						key := series{name: m.Name}
						for _, a := range p.Attributes {
							switch a.Key {
							case "client_type":
								key.client = a.Value.GetStringValue()
							case "channel":
								key.channel = a.Value.GetStringValue()
							case "direction":
								key.direction = a.Value.GetStringValue()
							case "kind", "result", "reason", "outcome", "queue", "scope", "limit":
								key.label += a.Key + "=" + a.Value.GetStringValue() + " "
							default:
								t.Fatalf("unexpected metric attribute %q", a.Key)
							}
						}
						values[key] = p.GetAsInt()
					}
				}
			}
		}
		return values
	}
}
