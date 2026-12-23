package telemetry

import (
	"context"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

func TestPoolMetricsReplaceAndForgetSnapshots(t *testing.T) {
	const poolNamespace = "production-metrics"
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })
	recorder, err := NewRecorder(provider.Meter(instrumentationName))
	if err != nil {
		t.Fatal(err)
	}
	collect := func() []metricdata.DataPoint[int64] {
		t.Helper()
		var data metricdata.ResourceMetrics
		if err := reader.Collect(t.Context(), &data); err != nil {
			t.Fatal(err)
		}
		for _, scope := range data.ScopeMetrics {
			for _, metric := range scope.Metrics {
				if metric.Name == "bb_worker_operator_pool_min_replicas" {
					if metric.Unit != "" {
						t.Fatalf("pool minimum unit = %q, want no export suffix", metric.Unit)
					}
					return metric.Data.(metricdata.Gauge[int64]).DataPoints
				}
			}
		}
		return nil
	}
	pool := PoolConfig{Namespace: poolNamespace, Name: "worker", UID: "first", Platform: "{}", SizeClass: "0", MinReplicas: 1}
	recorder.RecordPoolConfig(pool)
	other := pool
	other.Namespace = "dev"
	recorder.RecordPoolConfig(other)
	if got := len(collect()); got != 2 {
		t.Fatalf("pool series = %d, want separate namespace identities", got)
	}
	pool.UID, pool.MinReplicas, pool.InstanceNamePrefix = "replacement", 0, "tenant/project"
	pool.Platform, pool.SizeClass = `{"properties":[{"name":"pool","value":"new"}]}`, "4"
	recorder.RecordPoolConfig(pool)
	recorder.ForgetPoolConfig("dev", "worker")
	points := collect()
	if len(points) != 1 || points[0].Value != 0 {
		t.Fatalf("replacement minimum = %#v, want exactly one explicit zero", points)
	}
	attrs := points[0].Attributes
	for key, want := range map[string]string{
		"namespace": poolNamespace, "pool": "worker", "pool_uid": "replacement",
		"instance_name_prefix": "tenant/project", "platform": pool.Platform, "size_class": "4",
	} {
		got, ok := attrs.Value(attribute.Key(key))
		if !ok || got.AsString() != want {
			t.Errorf("attribute %s = %q, want %q", key, got.AsString(), want)
		}
	}
	recorder.ForgetPoolConfig(poolNamespace, "worker")
	for range 2 {
		if points := collect(); len(points) != 0 {
			t.Fatalf("deleted pool still exported: %#v", points)
		}
	}
	var disabled *Recorder
	disabled.RecordPoolConfig(pool)
	disabled.ForgetPoolConfig(poolNamespace, "worker")
}
