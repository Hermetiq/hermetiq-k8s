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

package controller

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	bbv1 "hermetiq.com/bb-worker/api/v1"
)

func persistentWorker(pw *bbv1.PersistentWorkersSpec) *bbv1.RbeWorker {
	worker := virtualWorkerWithPrefetching(nil)
	worker.Spec.Config.Generated.PersistentWorkers = pw
	return worker
}

// evalRunnerJsonnet evaluates the bb_runner configuration.
func evalRunnerJsonnet(t *testing.T, worker *bbv1.RbeWorker) map[string]any {
	t.Helper()
	data, err := renderGeneratedConfig(worker, workerJSONNet, runnerJSONNet, true)
	if err != nil {
		t.Fatalf("renderGeneratedConfig: %v", err)
	}
	data[commonLibsonnetKey] = stubCommonLibsonnet(false)
	return evalRenderedJsonnet(t, data, nil, runnerJSONNet)
}

func TestGeneratedPersistentWorkers(t *testing.T) {
	maximumCount, maximumMemory := int32(12), int64(32)<<30
	for _, tc := range []struct {
		name       string
		spec       bbv1.PersistentWorkersSpec
		wantWorker map[string]any
		wantLease  string
	}{
		{
			// The fixture's concurrency is 4.
			name: "defaults",
			wantWorker: map[string]any{
				"enablePersistentWorkers":  true,
				"maximumPersistentWorkers": float64(8),
			},
			wantLease: "60s",
		},
		{
			name: "all settings",
			spec: bbv1.PersistentWorkersSpec{
				MaximumCount:           &maximumCount,
				MaximumMemorySizeBytes: &maximumMemory,
				SessionLeaseDuration:   "90s",
			},
			wantWorker: map[string]any{
				"enablePersistentWorkers":                 true,
				"maximumPersistentWorkers":                float64(maximumCount),
				"maximumPersistentWorkersMemorySizeBytes": float64(maximumMemory),
			},
			wantLease: "90s",
		},
	} {
		for backend, newWorker := range map[string]func() *bbv1.RbeWorker{
			"virtual": func() *bbv1.RbeWorker { return virtualWorkerWithPrefetching(nil) },
			"native":  func() *bbv1.RbeWorker { return nativeWorker(nil) },
		} {
			t.Run(tc.name+"/"+backend, func(t *testing.T) {
				// The same pool without persistent workers. Enabling them must
				// add the expected fields and change nothing else, so that
				// existing pools keep the configuration they have.
				withoutConfig, withoutRunner := evalRunner(t, newWorker())
				withoutRunnerConfig := evalRunnerJsonnet(t, newWorker())
				for key := range withoutRunner {
					if strings.Contains(strings.ToLower(key), "persistent") {
						t.Errorf("pool without persistent workers sets %s", key)
					}
				}
				if _, ok := withoutRunnerConfig["persistentWorkers"]; ok {
					t.Error("bb_runner of a pool without persistent workers enables them")
				}

				worker := newWorker()
				worker.Spec.Config.Generated.PersistentWorkers = &tc.spec
				config, runner := evalRunner(t, worker)
				for key, want := range tc.wantWorker {
					if got := runner[key]; got != want {
						t.Errorf("%s = %#v, want %#v", key, got, want)
					}
					delete(runner, key)
				}
				if !reflect.DeepEqual(config, withoutConfig) {
					t.Errorf("unexpected changes to bb_worker:\nwith:    %#v\nwithout: %#v", config, withoutConfig)
				}

				runnerConfig := evalRunnerJsonnet(t, worker)
				want := map[string]any{
					"maximumWorkResponseSizeBytes": float64(64 << 20),
					"sessionLeaseDuration":         tc.wantLease,
				}
				if got := runnerConfig["persistentWorkers"]; !reflect.DeepEqual(got, want) {
					t.Errorf("persistentWorkers of bb_runner = %#v, want %#v", got, want)
				}
				delete(runnerConfig, "persistentWorkers")
				if !reflect.DeepEqual(runnerConfig, withoutRunnerConfig) {
					t.Errorf("unexpected changes to bb_runner:\nwith:    %#v\nwithout: %#v", runnerConfig, withoutRunnerConfig)
				}
			})
		}
	}
}

// Persistent workers and tenancy are independent of each other: the prefix
// makes the pool private in the same way as it does for other pools.
func TestGeneratedPersistentWorkersPrivatePool(t *testing.T) {
	worker := persistentWorker(&bbv1.PersistentWorkersSpec{})
	worker.Spec.Config.Generated.InstanceNamePrefix = tenantInstanceName
	_, runner := evalRunner(t, worker)
	if got := runner["instanceNamePrefix"]; got != tenantInstanceName {
		t.Errorf("instanceNamePrefix = %#v, want %q", got, tenantInstanceName)
	}
	if got := runner["enablePersistentWorkers"]; got != true {
		t.Errorf("enablePersistentWorkers = %#v, want true", got)
	}
}

func TestValidatePersistentWorkers(t *testing.T) {
	tooFew, enough := int32(3), int32(4)
	for _, tc := range []struct {
		name     string
		spec     bbv1.PersistentWorkersSpec
		platform []bbv1.PlatformProperty
		wantErr  string
	}{
		{name: "defaults"},
		{name: "as many as the concurrency", spec: bbv1.PersistentWorkersSpec{MaximumCount: &enough}},
		{name: "fewer than the concurrency", spec: bbv1.PersistentWorkersSpec{MaximumCount: &tooFew}, wantErr: "maximumCount 3 is lower than"},
		{name: "shortest lease", spec: bbv1.PersistentWorkersSpec{SessionLeaseDuration: "10s"}},
		{name: "lease that is too short", spec: bbv1.PersistentWorkersSpec{SessionLeaseDuration: "9.9s"}, wantErr: "must be at least 10s"},
		{name: "malformed lease", spec: bbv1.PersistentWorkersSpec{SessionLeaseDuration: "1m"}, wantErr: "sessionLeaseDuration"},
		{name: "key of a tool", platform: []bbv1.PlatformProperty{{Name: "persistentWorkerKey", Value: "abc"}}, wantErr: "must not contain"},
		{name: "protocol", platform: []bbv1.PlatformProperty{{Name: "persistentWorkerProtocol", Value: "json"}}, wantErr: "must not contain"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			worker := persistentWorker(&tc.spec)
			worker.Spec.Config.Generated.PlatformProperties = tc.platform
			assertSpecValidation(t, validateRbeWorkerSpec(worker, SpecPolicy{}), tc.wantErr)
		})
	}
}

func TestValidatePersistentWorkerImages(t *testing.T) {
	const (
		forkWorker    = "us-docker.pkg.dev/hermetiq-cloud/hermetiq-public/bb-worker:v1"
		forkInstaller = "us-docker.pkg.dev/hermetiq-cloud/hermetiq-public/bb-runner-installer:v1"
	)
	for _, tc := range []struct {
		name              string
		spec              *bbv1.PersistentWorkersSpec
		worker, installer string
		common            map[string]string
		wantErr           string
	}{
		{name: "fork", spec: &bbv1.PersistentWorkersSpec{}, worker: forkWorker, installer: forkInstaller},
		{name: "fork from the chart", spec: &bbv1.PersistentWorkersSpec{}, common: map[string]string{workerImageKey: forkWorker, runnerInstallerImageKey: forkInstaller}},
		{name: "upstream from the chart", spec: &bbv1.PersistentWorkersSpec{}, common: map[string]string{workerImageKey: "ghcr.io/buildbarn/bb-worker:1", runnerInstallerImageKey: forkInstaller}, wantErr: "spec.images.worker resolves to"},
		{name: "upstream installer by digest", spec: &bbv1.PersistentWorkersSpec{}, worker: forkWorker, installer: "ghcr.io/buildbarn/bb-runner-installer@sha256:00", wantErr: "spec.images.runnerInstaller resolves to"},
		{name: "upstream through a mirror", spec: &bbv1.PersistentWorkersSpec{}, worker: "mirror.example.com/ghcr/buildbarn/bb-worker", installer: forkInstaller, wantErr: "spec.images.worker resolves to"},
		{name: "upstream without persistent workers", worker: "ghcr.io/buildbarn/bb-worker:1", installer: "ghcr.io/buildbarn/bb-runner-installer:1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			worker := persistentWorker(tc.spec)
			worker.Spec.Images.Worker, worker.Spec.Images.RunnerInstaller = tc.worker, tc.installer
			workerImage, installerImage, err := resolveWorkerImages(worker, &corev1.ConfigMap{Data: tc.common})
			if err != nil {
				t.Fatalf("resolveWorkerImages: %v", err)
			}
			assertSpecValidation(t, validatePersistentWorkerImages(worker, workerImage, installerImage), tc.wantErr)
		})
	}
}

// A pool whose runner image contains bb_runner doesn't use the installer, so
// an upstream installer image that is still set must not block it.
func TestReconcilePersistentWorkersWithoutInstaller(t *testing.T) {
	for _, installerEnabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("installerEnabled=%t", installerEnabled), func(t *testing.T) {
			scheme := nameConflictScheme(t)
			worker := conflictWorker(false)
			worker.Spec.Images.Worker = "us-docker.pkg.dev/hermetiq-cloud/hermetiq-public/bb-worker:v1"
			worker.Spec.Images.RunnerInstaller = "ghcr.io/buildbarn/bb-runner-installer:1"
			worker.Spec.Runner.InstallerEnabled = &installerEnabled
			worker.Spec.Config.Generated.PersistentWorkers = &bbv1.PersistentWorkersSpec{}
			c := fake.NewClientBuilder().
				WithScheme(scheme).
				WithStatusSubresource(&bbv1.RbeWorker{}).
				WithObjects(worker, conflictCommonConfigMap()).
				Build()
			reconcileConflictWorker(t, c, scheme, worker)

			deployment := &appsv1.Deployment{}
			err := c.Get(context.Background(), client.ObjectKeyFromObject(worker), deployment)
			if installerEnabled {
				if !apierrors.IsNotFound(err) {
					t.Errorf("pool with an upstream installer got a Deployment, err=%v", err)
				}
				stored := &bbv1.RbeWorker{}
				if err := c.Get(context.Background(), client.ObjectKeyFromObject(worker), stored); err != nil {
					t.Fatal(err)
				}
				condition := meta.FindStatusCondition(stored.Status.Conditions, conditionConfigReady)
				if condition == nil || condition.Reason != reasonSpecInvalid || !strings.Contains(condition.Message, "spec.images.runnerInstaller") {
					t.Errorf("ConfigReady condition = %+v, want %s naming spec.images.runnerInstaller", condition, reasonSpecInvalid)
				}
				return
			}
			if err != nil {
				t.Fatalf("pool without an installer got no Deployment: %v", err)
			}
			for _, container := range deployment.Spec.Template.Spec.InitContainers {
				if container.Name == "bb-runner-installer" {
					t.Error("Deployment has an installer, even though it is disabled")
				}
			}
		})
	}
}

func assertSpecValidation(t *testing.T, err error, want string) {
	t.Helper()
	if want == "" {
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		return
	}
	var notReady *configNotReadyError
	if !errors.As(err, &notReady) || notReady.reason != reasonSpecInvalid || !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %v, want reason %q containing %q", err, reasonSpecInvalid, want)
	}
}
