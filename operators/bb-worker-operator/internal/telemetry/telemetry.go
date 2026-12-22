/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package telemetry

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/contrib/bridges/otelzap"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploggrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetricgrpc"
	otelmetric "go.opentelemetry.io/otel/metric"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	"go.uber.org/zap/zapcore"
)

const (
	instrumentationName = "hermetiq.com/bb-worker-operator"
	defaultServiceName  = "bb-worker-operator"

	resultSuccess = "success"
	resultError   = "error"
)

// Options configures OTLP export for operator-owned telemetry.
type Options struct {
	MetricsEnabled     bool
	LogsEnabled        bool
	Endpoint           string
	Insecure           bool
	ServiceName        string
	ResourceAttributes string
}

// Provider owns OTEL SDK providers and the controller metrics recorder.
type Provider struct {
	meterProvider  *sdkmetric.MeterProvider
	loggerProvider *sdklog.LoggerProvider
	logCore        zapcore.Core
	recorder       *Recorder
}

// Setup initializes OTEL exporters according to opts.
func Setup(ctx context.Context, opts Options) (*Provider, error) {
	p := &Provider{}
	if !opts.MetricsEnabled && !opts.LogsEnabled {
		return p, nil
	}

	res := buildResource(opts)
	if opts.MetricsEnabled {
		exporter, err := otlpmetricgrpc.New(ctx, metricExporterOptions(opts)...)
		if err != nil {
			return nil, fmt.Errorf("create OTLP metrics exporter: %w", err)
		}
		p.meterProvider = sdkmetric.NewMeterProvider(
			sdkmetric.WithResource(res),
			sdkmetric.WithReader(sdkmetric.NewPeriodicReader(exporter)),
		)

		recorder, err := NewRecorder(p.meterProvider.Meter(instrumentationName))
		if err != nil {
			_ = p.Shutdown(ctx)
			return nil, err
		}
		p.recorder = recorder
	}

	if opts.LogsEnabled {
		exporter, err := otlploggrpc.New(ctx, logExporterOptions(opts)...)
		if err != nil {
			_ = p.Shutdown(ctx)
			return nil, fmt.Errorf("create OTLP log exporter: %w", err)
		}
		p.loggerProvider = sdklog.NewLoggerProvider(
			sdklog.WithResource(res),
			sdklog.WithProcessor(sdklog.NewBatchProcessor(exporter)),
		)
		p.logCore = otelzap.NewCore(instrumentationName, otelzap.WithLoggerProvider(p.loggerProvider))
	}

	if p.meterProvider != nil {
		otel.SetMeterProvider(p.meterProvider)
	}
	if p.loggerProvider != nil {
		otel.SetLoggerProvider(p.loggerProvider)
	}

	return p, nil
}

// Recorder returns the operator metrics recorder, if metrics export is enabled.
func (p *Provider) Recorder() *Recorder {
	if p == nil {
		return nil
	}
	return p.recorder
}

// LogCore returns a zap core that mirrors logs to OTEL, if log export is enabled.
func (p *Provider) LogCore() zapcore.Core {
	if p == nil {
		return nil
	}
	return p.logCore
}

// Shutdown flushes and stops configured OTEL providers.
func (p *Provider) Shutdown(ctx context.Context) error {
	if p == nil {
		return nil
	}
	var errs []error
	if p.loggerProvider != nil {
		if err := p.loggerProvider.Shutdown(ctx); err != nil {
			errs = append(errs, fmt.Errorf("shutdown OTEL log provider: %w", err))
		}
	}
	if p.meterProvider != nil {
		if err := p.meterProvider.Shutdown(ctx); err != nil {
			errs = append(errs, fmt.Errorf("shutdown OTEL meter provider: %w", err))
		}
	}
	return errors.Join(errs...)
}

// Recorder emits low-cardinality metrics owned by the RbeWorker controller.
type Recorder struct {
	reconcileCount    otelmetric.Int64Counter
	reconcileDuration otelmetric.Float64Histogram
	errorCount        otelmetric.Int64Counter
	renderCount       otelmetric.Int64Counter
	applyCount        otelmetric.Int64Counter
	poolMu            sync.Mutex
	pools             map[poolKey]PoolConfig
}

// NewRecorder builds OTEL instruments used by the controller.
func NewRecorder(meter otelmetric.Meter) (*Recorder, error) {
	reconcileCount, err := meter.Int64Counter(
		"bb_worker_operator.reconcile.count",
		otelmetric.WithDescription("Number of RbeWorker reconciliation attempts."),
		otelmetric.WithUnit("1"),
	)
	if err != nil {
		return nil, fmt.Errorf("create reconcile counter: %w", err)
	}
	reconcileDuration, err := meter.Float64Histogram(
		"bb_worker_operator.reconcile.duration",
		otelmetric.WithDescription("RbeWorker reconciliation latency."),
		otelmetric.WithUnit("s"),
	)
	if err != nil {
		return nil, fmt.Errorf("create reconcile duration histogram: %w", err)
	}
	errorCount, err := meter.Int64Counter(
		"bb_worker_operator.error.count",
		otelmetric.WithDescription("Number of RbeWorker reconciliation errors."),
		otelmetric.WithUnit("1"),
	)
	if err != nil {
		return nil, fmt.Errorf("create error counter: %w", err)
	}
	renderCount, err := meter.Int64Counter(
		"bb_worker_operator.config.render.count",
		otelmetric.WithDescription("Number of generated config render attempts."),
		otelmetric.WithUnit("1"),
	)
	if err != nil {
		return nil, fmt.Errorf("create config render counter: %w", err)
	}
	applyCount, err := meter.Int64Counter(
		"bb_worker_operator.resource.apply.count",
		otelmetric.WithDescription("Number of managed Kubernetes resource apply attempts."),
		otelmetric.WithUnit("1"),
	)
	if err != nil {
		return nil, fmt.Errorf("create resource apply counter: %w", err)
	}
	r := &Recorder{
		reconcileCount:    reconcileCount,
		reconcileDuration: reconcileDuration,
		errorCount:        errorCount,
		renderCount:       renderCount,
		applyCount:        applyCount,
		pools:             make(map[poolKey]PoolConfig),
	}
	if err := r.registerPoolMetrics(meter); err != nil {
		return nil, err
	}
	return r, nil
}

// RecordReconcile records the outcome and latency of a RbeWorker reconcile.
func (r *Recorder) RecordReconcile(ctx context.Context, mode string, autoscaling bool, result string, duration time.Duration) {
	if r == nil {
		return
	}
	attrs := []attribute.KeyValue{
		attribute.String("config.mode", mode),
		attribute.Bool("autoscaling.enabled", autoscaling),
		attribute.String("result", result),
	}
	r.reconcileCount.Add(ctx, 1, otelmetric.WithAttributes(attrs...))
	r.reconcileDuration.Record(ctx, duration.Seconds(), otelmetric.WithAttributes(attrs...))
}

// RecordError records a reconciliation error by reason.
func (r *Recorder) RecordError(ctx context.Context, reason string) {
	if r == nil {
		return
	}
	r.errorCount.Add(ctx, 1, otelmetric.WithAttributes(attribute.String("reason", reason)))
}

// RecordRender records generated config render attempts.
func (r *Recorder) RecordRender(ctx context.Context, mode string, err error) {
	if r == nil {
		return
	}
	result := resultSuccess
	if err != nil {
		result = resultError
	}
	r.renderCount.Add(ctx, 1, otelmetric.WithAttributes(
		attribute.String("config.mode", mode),
		attribute.String("result", result),
	))
}

// RecordApply records create-or-patch attempts for managed resources.
func (r *Recorder) RecordApply(ctx context.Context, resourceKind string, err error) {
	if r == nil {
		return
	}
	result := resultSuccess
	if err != nil {
		result = resultError
	}
	r.applyCount.Add(ctx, 1, otelmetric.WithAttributes(
		attribute.String("resource.kind", resourceKind),
		attribute.String("result", result),
	))
}

func buildResource(opts Options) *resource.Resource {
	serviceName := opts.ServiceName
	if serviceName == "" {
		serviceName = defaultServiceName
	}
	attrs := make([]attribute.KeyValue, 0, 6)
	attrs = append(attrs, attribute.String("service.name", serviceName))
	attrs = append(attrs, envAttribute("service.namespace", "OTEL_SERVICE_NAMESPACE")...)
	attrs = append(attrs, envAttribute("service.version", "OTEL_SERVICE_VERSION")...)
	attrs = append(attrs, envAttribute("k8s.pod.name", "POD_NAME")...)
	attrs = append(attrs, envAttribute("k8s.namespace.name", "POD_NAMESPACE")...)
	attrs = append(attrs, envAttribute("k8s.node.name", "NODE_NAME")...)
	attrs = append(attrs, parseResourceAttributes(opts.ResourceAttributes)...)
	return resource.NewWithAttributes("", attrs...)
}

func envAttribute(key, envName string) []attribute.KeyValue {
	value := os.Getenv(envName)
	if value == "" {
		return nil
	}
	return []attribute.KeyValue{attribute.String(key, value)}
}

func parseResourceAttributes(raw string) []attribute.KeyValue {
	if raw == "" {
		return nil
	}
	pairs := strings.Split(raw, ",")
	attrs := make([]attribute.KeyValue, 0, len(pairs))
	for _, pair := range pairs {
		key, value, ok := strings.Cut(strings.TrimSpace(pair), "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		value = strings.TrimSpace(value)
		// PathUnescape preserves literal '+' characters. Retain the undecoded
		// value on malformed escapes, as the OTEL SDK does.
		decoded, err := url.PathUnescape(value)
		if err != nil {
			otel.Handle(err)
		} else {
			value = decoded
		}
		attrs = append(attrs, attribute.String(key, value))
	}
	return attrs
}

func metricExporterOptions(opts Options) []otlpmetricgrpc.Option {
	exporterOptions := make([]otlpmetricgrpc.Option, 0, 2)
	if opts.Endpoint != "" {
		if hasScheme(opts.Endpoint) {
			exporterOptions = append(exporterOptions, otlpmetricgrpc.WithEndpointURL(opts.Endpoint))
		} else {
			exporterOptions = append(exporterOptions, otlpmetricgrpc.WithEndpoint(opts.Endpoint))
		}
	}
	if opts.Insecure {
		exporterOptions = append(exporterOptions, otlpmetricgrpc.WithInsecure())
	}
	return exporterOptions
}

func logExporterOptions(opts Options) []otlploggrpc.Option {
	exporterOptions := make([]otlploggrpc.Option, 0, 2)
	if opts.Endpoint != "" {
		if hasScheme(opts.Endpoint) {
			exporterOptions = append(exporterOptions, otlploggrpc.WithEndpointURL(opts.Endpoint))
		} else {
			exporterOptions = append(exporterOptions, otlploggrpc.WithEndpoint(opts.Endpoint))
		}
	}
	if opts.Insecure {
		exporterOptions = append(exporterOptions, otlploggrpc.WithInsecure())
	}
	return exporterOptions
}

func hasScheme(endpoint string) bool {
	return strings.HasPrefix(endpoint, "http://") || strings.HasPrefix(endpoint, "https://")
}
