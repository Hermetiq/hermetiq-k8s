package controller

import (
	"strconv"

	remoteexecution "github.com/bazelbuild/remote-apis/build/bazel/remote/execution/v2"
	"github.com/buildbarn/bb-remote-execution/pkg/scheduler/platform"
	"github.com/buildbarn/bb-storage/pkg/digest"

	bbv1 "hermetiq.com/bb-worker/api/v1"
	"hermetiq.com/bb-worker/internal/telemetry"
)

func workerPlatform(generated *bbv1.GeneratedConfigSpec) *remoteexecution.Platform {
	p := &remoteexecution.Platform{}
	for _, property := range sortedPlatformProperties(generated.PlatformProperties) {
		p.Properties = append(p.Properties, &remoteexecution.Platform_Property{
			Name: property.Name, Value: property.Value,
		})
	}
	return p
}

func poolMetricConfig(worker *bbv1.RbeWorker) *telemetry.PoolConfig {
	generated := worker.Spec.Config.Generated
	if !worker.DeletionTimestamp.IsZero() || worker.UID == "" ||
		!isAutoscalingEnabled(worker) || generated == nil {
		return nil
	}
	// Describe the worker's queue, independently of any KEDA query override.
	prefix, err := digest.NewInstanceName(generated.InstanceNamePrefix)
	if err != nil {
		return nil
	}
	p := workerPlatform(generated)
	// Use the scheduler's marshaler, including empty platforms and escaping.
	key, err := platform.NewKey(prefix, p)
	if err != nil {
		return nil
	}
	return &telemetry.PoolConfig{
		Namespace:          worker.Namespace,
		Name:               worker.Name,
		UID:                string(worker.UID),
		InstanceNamePrefix: generated.InstanceNamePrefix,
		Platform:           key.GetPlatformString(),
		SizeClass:          strconv.Itoa(int(defaultInt32(generated.SizeClass, 0))),
		MinReplicas:        int64(defaultInt32(worker.Spec.Autoscaling.MinReplicas, 0)),
	}
}

func (r *RbeWorkerReconciler) recordPoolMetrics(namespace, name string, pool *telemetry.PoolConfig) {
	if r.Recorder == nil {
		return
	}
	if pool == nil {
		r.Recorder.ForgetPoolConfig(namespace, name)
		return
	}
	r.Recorder.RecordPoolConfig(*pool)
}
