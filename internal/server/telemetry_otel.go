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
