package server

import (
	"context"
	"fmt"
	"os"
	"strings"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
)

// StartMetricExport enables OTLP/HTTP when an endpoint has been configured.
// Call before serving sockets. The periodic reader collects independently of relay writes.
func (s *Server) StartMetricExport(ctx context.Context, version string) (*sdkmetric.MeterProvider, error) {
	if strings.EqualFold(os.Getenv("OTEL_SDK_DISABLED"), "true") || os.Getenv("OTEL_METRICS_EXPORTER") == "none" ||
		(os.Getenv("OTEL_EXPORTER_OTLP_METRICS_ENDPOINT") == "" && os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT") == "") {
		return nil, nil
	}
	protocol := os.Getenv("OTEL_EXPORTER_OTLP_METRICS_PROTOCOL")
	if protocol == "" {
		protocol = os.Getenv("OTEL_EXPORTER_OTLP_PROTOCOL")
	}
	if protocol != "" && protocol != "http/protobuf" {
		return nil, fmt.Errorf("relay metrics require OTLP http/protobuf, got %q", protocol)
	}

	res, err := resource.New(ctx, resource.WithService(), resource.WithTelemetrySDK(),
		resource.WithAttributes(attribute.String("service.name", "outpost"), attribute.String("service.version", version)),
		resource.WithFromEnv())
	if err != nil {
		return nil, err
	}
	exporter, err := otlpmetrichttp.New(ctx)
	if err != nil {
		return nil, err
	}
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithResource(res), sdkmetric.WithReader(sdkmetric.NewPeriodicReader(exporter)))
	if err := s.registerMetrics(provider.Meter("outpost/relay")); err != nil {
		_ = provider.Shutdown(ctx)
		return nil, err
	}
	return provider, nil
}

func (s *Server) registerMetrics(m metric.Meter) error {
	users, err := m.Int64ObservableGauge("outpost.relay.users.connected")
	if err != nil {
		return err
	}
	devices, err := m.Int64ObservableGauge("outpost.relay.devices.connected")
	if err != nil {
		return err
	}
	registered, err := m.Int64ObservableGauge("outpost.devices.registered")
	if err != nil {
		return err
	}
	clientUsers, err := m.Int64ObservableGauge("outpost.relay.client.users")
	if err != nil {
		return err
	}
	clients, err := m.Int64ObservableGauge("outpost.relay.client.connections")
	if err != nil {
		return err
	}
	messages, err := m.Int64ObservableCounter("outpost.relay.websocket.messages")
	if err != nil {
		return err
	}
	bytes, err := m.Int64ObservableCounter("outpost.relay.websocket.bytes", metric.WithUnit("By"))
	if err != nil {
		return err
	}

	meshChannels, err := m.Int64ObservableGauge("outpost.relay.mesh.channels")
	if err != nil {
		return err
	}
	meshPeers, err := m.Int64ObservableGauge("outpost.relay.mesh.peers")
	if err != nil {
		return err
	}
	meshOpens, err := m.Int64ObservableCounter("outpost.relay.mesh.opens")
	if err != nil {
		return err
	}
	meshMessages, err := m.Int64ObservableCounter("outpost.relay.mesh.messages")
	if err != nil {
		return err
	}
	meshBytes, err := m.Int64ObservableCounter("outpost.relay.mesh.bytes", metric.WithUnit("By"))
	if err != nil {
		return err
	}
	meshOpenTime, err := m.Float64Histogram("outpost.relay.mesh.open.duration", metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5))
	if err != nil {
		return err
	}
	hostCloses, err := m.Int64ObservableCounter("outpost.relay.host.closes")
	if err != nil {
		return err
	}
	corrections, err := m.Int64ObservableCounter("outpost.relay.recheck.corrections")
	if err != nil {
		return err
	}
	listens, err := m.Int64ObservableCounter("outpost.relay.events.listens")
	if err != nil {
		return err
	}
	drainMachines, err := m.Int64ObservableCounter("outpost.relay.drain.machines")
	if err != nil {
		return err
	}
	drainClients, err := m.Int64ObservableCounter("outpost.relay.drain.clients")
	if err != nil {
		return err
	}
	muxSockets, err := m.Int64ObservableGauge("outpost.relay.mux.sockets")
	if err != nil {
		return err
	}
	muxChannels, err := m.Int64ObservableGauge("outpost.relay.mux.channels")
	if err != nil {
		return err
	}
	muxDials, err := m.Int64ObservableCounter("outpost.relay.mux.dials")
	if err != nil {
		return err
	}
	draining, err := m.Int64ObservableGauge("outpost.relay.draining")
	if err != nil {
		return err
	}
	shedding, err := m.Int64ObservableGauge("outpost.relay.memory.shedding")
	if err != nil {
		return err
	}
	shedRefusals, err := m.Int64ObservableCounter("outpost.relay.memory.refusals")
	if err != nil {
		return err
	}
	heldBytes, err := m.Int64ObservableGauge("outpost.relay.held.bytes", metric.WithUnit("By"))
	if err != nil {
		return err
	}
	heldPeak, err := m.Int64ObservableGauge("outpost.relay.held.peak", metric.WithUnit("By"))
	if err != nil {
		return err
	}
	heldOver, err := m.Int64ObservableCounter("outpost.relay.held.over")
	if err != nil {
		return err
	}
	alertsHeld, err := m.Int64ObservableCounter("outpost.relay.alerts.held")
	if err != nil {
		return err
	}
	alertsKept, err := m.Int64ObservableCounter("outpost.relay.alerts.kept")
	if err != nil {
		return err
	}
	signinEnded, err := m.Int64ObservableCounter("outpost.relay.signin.ended")
	if err != nil {
		return err
	}
	signinRefused, err := m.Int64ObservableCounter("outpost.relay.signin.refusals")
	if err != nil {
		return err
	}
	record := func(seconds float64, kind string, failed bool) {
		meshOpenTime.Record(context.Background(), seconds, metric.WithAttributes(attribute.String("kind", kind), attribute.String("result", result(failed))))
	}
	s.meshOpenTime.Store(&record)
	_, err = m.RegisterCallback(func(ctx context.Context, o metric.Observer) error {
		st := &s.stats
		for k, kind := range [2]string{meshClient, meshLink} {
			o.ObserveInt64(meshChannels, st.meshChannels[k].Load(), metric.WithAttributes(attribute.String("kind", kind)))
			for f := range 2 {
				o.ObserveInt64(meshOpens, st.meshOpens[k][f].Load(), metric.WithAttributes(attribute.String("kind", kind), attribute.String("result", result(f == 1))))
			}
		}
		for d, direction := range [2]string{"out", "in"} {
			label := metric.WithAttributes(attribute.String("direction", direction))
			o.ObserveInt64(meshMessages, st.meshMessages[d].Load(), label)
			o.ObserveInt64(meshBytes, st.meshBytes[d].Load(), label)
		}
		o.ObserveInt64(meshPeers, int64(s.mesh.peerCount()))
		for i, reason := range closeReasonNames {
			o.ObserveInt64(hostCloses, st.closes[i].Load(), metric.WithAttributes(attribute.String("reason", reason)))
		}
		for i, kind := range correctionNames {
			o.ObserveInt64(corrections, st.corrections[i].Load(), metric.WithAttributes(attribute.String("kind", kind)))
		}
		o.ObserveInt64(listens, st.listens.Load())
		o.ObserveInt64(drainMachines, st.drainMoved.Load(), metric.WithAttributes(attribute.String("outcome", "moved")))
		o.ObserveInt64(drainMachines, st.drainClosed.Load(), metric.WithAttributes(attribute.String("outcome", "closed")))
		o.ObserveInt64(drainClients, st.drainClientsLeft.Load(), metric.WithAttributes(attribute.String("outcome", "moved")))
		o.ObserveInt64(drainClients, st.drainClientsClosed.Load(), metric.WithAttributes(attribute.String("outcome", "closed")))
		s.mu.Lock()
		sockets := len(s.muxes)
		s.mu.Unlock()
		o.ObserveInt64(muxSockets, int64(sockets))
		o.ObserveInt64(muxChannels, st.muxChannels.Load())
		o.ObserveInt64(muxDials, st.muxDials[0].Load(), metric.WithAttributes(attribute.String("result", "ok")))
		o.ObserveInt64(muxDials, st.muxDials[1].Load(), metric.WithAttributes(attribute.String("result", "failed")))
		var d int64
		if s.notReady.Load() {
			d = 1
		}
		o.ObserveInt64(draining, d)
		var shed int64
		if s.shedding.Load() {
			shed = 1
		}
		o.ObserveInt64(shedding, shed)
		for i, kind := range shedKindNames {
			o.ObserveInt64(shedRefusals, st.shed[i].Load(), metric.WithAttributes(attribute.String("kind", kind)))
		}
		for i, queue := range heldKindNames {
			o.ObserveInt64(heldBytes, s.held.kinds[i].Load(), metric.WithAttributes(attribute.String("queue", queue)))
		}
		peakProcess, peakAccount := s.heldPeaks()
		o.ObserveInt64(heldPeak, peakProcess, metric.WithAttributes(attribute.String("scope", "process")))
		o.ObserveInt64(heldPeak, peakAccount, metric.WithAttributes(attribute.String("scope", "account")))
		for i, limit := range heldLimitNames {
			o.ObserveInt64(heldOver, s.held.closed[i].Load(), metric.WithAttributes(attribute.String("limit", limit), attribute.String("outcome", "closed")))
			o.ObserveInt64(heldOver, s.held.logged[i].Load(), metric.WithAttributes(attribute.String("limit", limit), attribute.String("outcome", "logged")))
		}
		for i, outcome := range heldOutcomeNames {
			o.ObserveInt64(alertsHeld, st.alertsHeld[i].Load(), metric.WithAttributes(attribute.String("outcome", outcome)))
		}
		for i, outcome := range keptOutcomeNames {
			o.ObserveInt64(alertsKept, st.alertsKept[i].Load(), metric.WithAttributes(attribute.String("outcome", outcome)))
		}
		for i, outcome := range signinOutcomeNames {
			o.ObserveInt64(signinEnded, st.signinEnded[i].Load(), metric.WithAttributes(attribute.String("outcome", outcome)))
		}
		for i, kind := range refusedKindNames {
			o.ObserveInt64(signinRefused, st.signinRefused[i].Load(), metric.WithAttributes(attribute.String("kind", kind)))
		}
		return nil
	}, meshChannels, meshPeers, meshOpens, meshMessages, meshBytes, hostCloses, corrections, listens, drainMachines, drainClients, draining, shedding, shedRefusals, muxSockets, muxChannels, muxDials, heldBytes, heldPeak, heldOver, alertsHeld, alertsKept, signinEnded, signinRefused)
	if err != nil {
		return err
	}

	traffic := new(relayTraffic)
	_, err = m.RegisterCallback(func(ctx context.Context, o metric.Observer) error {
		c := s.connections()
		o.ObserveInt64(users, int64(c.Users))
		o.ObserveInt64(devices, int64(c.Devices))
		for typ, count := range c.Clients {
			label := metric.WithAttributes(attribute.String("client_type", typ))
			o.ObserveInt64(clients, int64(count.Sockets), label)
			o.ObserveInt64(clientUsers, int64(count.Users), label)
		}
		for path, attrs := range [streamCount][2]string{{"control", "in"}, {"control", "out"}, {"relay", "in"}, {"relay", "out"}} {
			labels := metric.WithAttributes(attribute.String("channel", attrs[0]), attribute.String("direction", attrs[1]))
			o.ObserveInt64(messages, traffic[path].messages.Load(), labels)
			o.ObserveInt64(bytes, traffic[path].bytes.Load(), labels)
		}
		return nil
	}, users, devices, clients, clientUsers, messages, bytes)
	if err != nil {
		return err
	}
	_, err = m.RegisterCallback(func(ctx context.Context, o metric.Observer) error {
		n, err := s.Devices.CountDevices(ctx)
		if err == nil {
			o.ObserveInt64(registered, n)
		}
		return err
	}, registered)
	if err == nil {
		s.traffic = traffic
	}
	return err
}

func result(failed bool) string {
	if failed {
		return "failed"
	}
	return "ok"
}
