package telemetry

import (
	"context"
	"fmt"

	"go.opentelemetry.io/otel/attribute"
	otelmetric "go.opentelemetry.io/otel/metric"
)

// PoolConfig identifies one configured scheduler queue and its warm minimum.
// Platform uses the scheduler's canonical JSON, not a label inferred from a name.
type PoolConfig struct {
	Namespace          string
	Name               string
	UID                string
	InstanceNamePrefix string
	Platform           string
	SizeClass          string
	MinReplicas        int64
}

type poolKey struct {
	namespace string
	name      string
}

func (r *Recorder) registerPoolMetrics(meter otelmetric.Meter) error {
	minimum, err := meter.Int64ObservableGauge(
		"bb_worker_operator_pool_min_replicas",
		otelmetric.WithDescription("Configured minimum replicas of a reconciled generated RbeWorker pool; excludes cron floors."),
	)
	if err != nil {
		return fmt.Errorf("create pool minimum gauge: %w", err)
	}
	_, err = meter.RegisterCallback(func(_ context.Context, observer otelmetric.Observer) error {
		r.poolMu.Lock()
		defer r.poolMu.Unlock()
		for _, pool := range r.pools {
			observer.ObserveInt64(minimum, pool.MinReplicas, otelmetric.WithAttributes(
				attribute.String("namespace", pool.Namespace),
				attribute.String("pool", pool.Name),
				attribute.String("pool_uid", pool.UID),
				attribute.String("instance_name_prefix", pool.InstanceNamePrefix),
				attribute.String("platform", pool.Platform),
				attribute.String("size_class", pool.SizeClass),
			))
		}
		return nil
	}, minimum)
	if err != nil {
		return fmt.Errorf("register pool minimum callback: %w", err)
	}
	return nil
}

// RecordPoolConfig replaces the complete snapshot, including an earlier UID or
// queue identity for this name. Zero is an explicit configured zero minimum.
func (r *Recorder) RecordPoolConfig(pool PoolConfig) {
	if r == nil {
		return
	}
	r.poolMu.Lock()
	defer r.poolMu.Unlock()
	r.pools[poolKey{namespace: pool.Namespace, name: pool.Name}] = pool
}

// ForgetPoolConfig stops exporting a deleted or currently unverifiable pool.
func (r *Recorder) ForgetPoolConfig(namespace, name string) {
	if r == nil {
		return
	}
	r.poolMu.Lock()
	defer r.poolMu.Unlock()
	delete(r.pools, poolKey{namespace: namespace, name: name})
}
