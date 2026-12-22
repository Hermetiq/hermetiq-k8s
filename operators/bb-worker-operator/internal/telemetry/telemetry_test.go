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
	"slices"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

func TestProviderNilAndDisabledSafety(t *testing.T) {
	ctx := context.Background()

	var nilProvider *Provider
	if nilProvider.Recorder() != nil {
		t.Fatal("nilProvider.Recorder() != nil")
	}
	if nilProvider.LogCore() != nil {
		t.Fatal("nilProvider.LogCore() != nil")
	}
	if err := nilProvider.Shutdown(ctx); err != nil {
		t.Fatalf("nilProvider.Shutdown() error = %v", err)
	}

	var nilRecorder *Recorder
	nilRecorder.RecordReconcile(ctx, "generated", false, "success", 10*time.Millisecond)
	nilRecorder.RecordError(ctx, "InvalidSpec")
	nilRecorder.RecordRender(ctx, "generated", nil)
	nilRecorder.RecordApply(ctx, "Deployment", nil)

	provider, err := Setup(ctx, Options{})
	if err != nil {
		t.Fatalf("Setup(disabled) error = %v", err)
	}
	if provider.Recorder() != nil {
		t.Fatal("provider.Recorder() != nil when metrics disabled")
	}
	if provider.LogCore() != nil {
		t.Fatal("provider.LogCore() != nil when logs disabled")
	}
	if err := provider.Shutdown(ctx); err != nil {
		t.Fatalf("provider.Shutdown() error = %v", err)
	}
}

func TestRecorderCollectsMetrics(t *testing.T) {
	ctx := context.Background()
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	defer func() {
		_ = mp.Shutdown(ctx)
	}()

	recorder, err := NewRecorder(mp.Meter(instrumentationName))
	if err != nil {
		t.Fatalf("NewRecorder() error = %v", err)
	}

	recorder.RecordReconcile(ctx, "generated", true, "success", 250*time.Millisecond)
	recorder.RecordError(ctx, "InvalidSpec")
	recorder.RecordRender(ctx, "generated", nil)
	recorder.RecordRender(ctx, "generated", errors.New("render boom"))
	recorder.RecordApply(ctx, "Deployment", nil)
	recorder.RecordApply(ctx, "ScaledObject", errors.New("apply boom"))

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(ctx, &rm); err != nil {
		t.Fatalf("reader.Collect() error = %v", err)
	}
	if len(rm.ScopeMetrics) != 1 {
		t.Fatalf("len(ScopeMetrics) = %d, want 1", len(rm.ScopeMetrics))
	}

	seen := make(map[string]metricdata.Metrics)
	for _, m := range rm.ScopeMetrics[0].Metrics {
		seen[m.Name] = m
	}

	wantMetrics := []string{
		"bb_worker_operator.reconcile.count",
		"bb_worker_operator.reconcile.duration",
		"bb_worker_operator.error.count",
		"bb_worker_operator.config.render.count",
		"bb_worker_operator.resource.apply.count",
	}
	for _, name := range wantMetrics {
		if _, ok := seen[name]; !ok {
			t.Errorf("missing expected metric %q", name)
		}
	}
}

func TestBuildResourceAndParseResourceAttributes(t *testing.T) {
	t.Setenv("OTEL_SERVICE_NAMESPACE", "buildbarn")
	t.Setenv("OTEL_SERVICE_VERSION", "v1.2.3")
	t.Setenv("POD_NAME", "bb-worker-operator-0")
	t.Setenv("POD_NAMESPACE", "bb-system")
	t.Setenv("NODE_NAME", "node-a")

	res := buildResource(Options{
		ResourceAttributes: "deployment.environment = prod , invalid_entry, =emptykey, team=infra",
	})

	got := make(map[attribute.Key]string)
	for _, kv := range res.Attributes() {
		got[kv.Key] = kv.Value.AsString()
	}

	want := map[attribute.Key]string{
		"service.name":           defaultServiceName,
		"service.namespace":      "buildbarn",
		"service.version":        "v1.2.3",
		"k8s.pod.name":           "bb-worker-operator-0",
		"k8s.namespace.name":     "bb-system",
		"k8s.node.name":          "node-a",
		"deployment.environment": "prod",
		"team":                   "infra",
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("resource attribute %q = %q, want %q", k, got[k], v)
		}
	}
}

func TestParseResourceAttributesEncoding(t *testing.T) {
	const (
		literalPlus = "a+b"
		invalidHex  = "prod%GG"
	)
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "space", raw: "prod%20us-east", want: "prod us-east"},
		{name: "delimiters", raw: "a%2Cb%3Dc", want: "a,b=c"},
		{name: "lowercase escapes", raw: "a%2cb%3dc", want: "a,b=c"},
		{name: "unicode", raw: "caf%C3%A9", want: "café"},
		{name: "literal plus", raw: literalPlus, want: literalPlus},
		{name: "encoded plus", raw: "a%2Bb", want: literalPlus},
		{name: "decode once", raw: "%2520", want: "%20"},
		{name: "encoded surrounding spaces", raw: " %20prod%20 ", want: " prod "},
		{name: "empty", raw: "", want: ""},
		{name: "bare percent", raw: "prod%", want: "prod%"},
		{name: "incomplete escape", raw: "prod%2", want: "prod%2"},
		{name: "invalid hex", raw: invalidHex, want: invalidHex},
		{name: "mixed valid and invalid", raw: "prod%20%GG", want: "prod%20%GG"},
		{name: "invalid with surrounding whitespace", raw: " " + invalidHex + " ", want: invalidHex},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := parseResourceAttributes("deployment.environment=" + tt.raw + ",team=infra")
			want := []attribute.KeyValue{
				attribute.String("deployment.environment", tt.want),
				attribute.String("team", "infra"),
			}
			if !slices.Equal(got, want) {
				t.Errorf("parseResourceAttributes() = %v, want %v", got, want)
			}
		})
	}
}

func TestCollectedMetricsResourceDecodesEnvironmentAttributes(t *testing.T) {
	const raw = "deployment.environment=prod%20us-east,team=build%2Cinfra%3Dops+ci"
	t.Setenv("OTEL_RESOURCE_ATTRIBUTES", raw)
	ctx := context.Background()
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(
		sdkmetric.WithResource(buildResource(Options{ResourceAttributes: raw})),
		sdkmetric.WithReader(reader),
	)
	t.Cleanup(func() { _ = mp.Shutdown(ctx) })
	recorder, err := NewRecorder(mp.Meter(instrumentationName))
	if err != nil {
		t.Fatal(err)
	}
	recorder.RecordError(ctx, "InvalidSpec")
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(ctx, &rm); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[attribute.Key]string{
		"deployment.environment": "prod us-east",
		"team":                   "build,infra=ops+ci",
	} {
		got, ok := rm.Resource.Set().Value(key)
		if !ok || got.AsString() != want {
			t.Errorf("collected resource attribute %q = %q (present: %t), want %q", key, got.AsString(), ok, want)
		}
	}
}

func TestExporterOptionsAndHasScheme(t *testing.T) {
	if !hasScheme("http://collector:4317") || !hasScheme("https://collector:4317") {
		t.Fatal("hasScheme() = false for http/https URL")
	}
	if hasScheme("collector:4317") {
		t.Fatal("hasScheme() = true for host:port")
	}

	if opts := metricExporterOptions(Options{Endpoint: "collector:4317", Insecure: true}); len(opts) != 2 {
		t.Fatalf("len(metricExporterOptions) = %d, want 2", len(opts))
	}
	if opts := metricExporterOptions(Options{Endpoint: "http://collector:4317"}); len(opts) != 1 {
		t.Fatalf("len(metricExporterOptions URL) = %d, want 1", len(opts))
	}
	if opts := logExporterOptions(Options{Endpoint: "collector:4317", Insecure: true}); len(opts) != 2 {
		t.Fatalf("len(logExporterOptions) = %d, want 2", len(opts))
	}
	if opts := logExporterOptions(Options{Endpoint: "https://collector:4317"}); len(opts) != 1 {
		t.Fatalf("len(logExporterOptions URL) = %d, want 1", len(opts))
	}
}
