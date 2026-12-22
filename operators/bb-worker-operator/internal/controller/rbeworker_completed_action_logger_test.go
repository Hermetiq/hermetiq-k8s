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
	"reflect"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"

	bbv1 "hermetiq.com/bb-worker/api/v1"
)

func TestGeneratedCompletedActionLoggerEnvironment(t *testing.T) {
	const configuredAddress = "bep-nats-pub.original.svc.cluster.local:50091"
	const overrideAddress = "bep-nats-pub.override.svc.cluster.local:50091"
	for _, tc := range []struct {
		name    string
		address string
		env     []corev1.EnvVar
		want    corev1.EnvVar
	}{
		{
			name: "existing CR address", address: configuredAddress,
			want: corev1.EnvVar{Name: bbcalAddressEnvName, Value: configuredAddress},
		},
		{
			name: "logging disabled", want: corev1.EnvVar{Name: bbcalAddressEnvName},
		},
		{
			name: "explicit env overrides CR", address: configuredAddress,
			env:  []corev1.EnvVar{{Name: bbcalAddressEnvName, Value: overrideAddress}},
			want: corev1.EnvVar{Name: bbcalAddressEnvName, Value: overrideAddress},
		},
		{
			name: "env without CR address",
			env:  []corev1.EnvVar{{Name: bbcalAddressEnvName, Value: overrideAddress}},
			want: corev1.EnvVar{Name: bbcalAddressEnvName, Value: overrideAddress},
		},
		{
			name: "explicit empty env disables logging", address: configuredAddress,
			env:  []corev1.EnvVar{{Name: bbcalAddressEnvName}},
			want: corev1.EnvVar{Name: bbcalAddressEnvName},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			worker := generatedWorker("worker-cal", "buildbarn")
			worker.Spec.Config.Generated.CompletedActionLoggerAddress = tc.address
			worker.Spec.Worker.Env = append([]corev1.EnvVar{{Name: "CUSTOM", Value: "preserved"}}, tc.env...)
			container := workerContainer(worker, resolvedConfig{}, "/worker", "/storage-worker-cas")
			assertLoggerEnv(t, container, tc.want)
			if envValue(container, "CUSTOM") != "preserved" {
				t.Fatal("custom worker env was lost")
			}

			data, err := renderGeneratedConfig(worker, workerJSONNet, runnerJSONNet, true)
			if err != nil {
				t.Fatal(err)
			}
			for name, body := range data {
				if strings.Contains(body, configuredAddress) || strings.Contains(body, overrideAddress) {
					t.Errorf("%s contains an environment-specific logger address", name)
				}
			}
			cfg := evalWorkerJsonnet(t, worker, false)
			if tc.want.Value == "" {
				if _, ok := cfg["completedActionLoggers"]; ok {
					t.Fatal("empty address must disable completed-action logging")
				}
				return
			}
			want := []any{map[string]any{
				"client":               map[string]any{"address": tc.want.Value},
				"maximumSendQueueSize": float64(1000),
			}}
			if !reflect.DeepEqual(cfg["completedActionLoggers"], want) {
				t.Errorf("completedActionLoggers = %#v, want %#v", cfg["completedActionLoggers"], want)
			}
		})
	}
}

func TestGeneratedCompletedActionLoggerValueFromAndCustomCommon(t *testing.T) {
	worker := generatedWorker("worker-cal", "buildbarn")
	worker.Spec.Config.Generated.CompletedActionLoggerAddress = "cal.default:50091"
	wantEnv := corev1.EnvVar{
		Name: bbcalAddressEnvName,
		ValueFrom: &corev1.EnvVarSource{ConfigMapKeyRef: &corev1.ConfigMapKeySelector{
			Name: "worker-endpoints",
			Key:  "completed-action-logger",
		}},
	}
	worker.Spec.Worker.Env = []corev1.EnvVar{wantEnv}
	assertLoggerEnv(t, workerContainer(worker, resolvedConfig{}, "/worker", "/storage-worker-cas"), wantEnv)

	data, err := renderGeneratedConfig(worker, workerJSONNet, runnerJSONNet, false)
	if err != nil {
		t.Fatal(err)
	}
	// A custom worker-common continues to receive a resolved string through the
	// existing interface. The same Jsonnet must work with different pod environments.
	data[generatedWorkerCommonKey] = `{ workerConfig(config):: { address: config.completedActionLoggerAddress } }`
	for _, address := range []string{"cal.first:50091", "cal.second:50091"} {
		cfg := evalRenderedWorkerJsonnet(t, data, map[string]string{bbcalAddressEnvName: address})
		if cfg["address"] != address {
			t.Errorf("custom worker-common received address %v, want %s", cfg["address"], address)
		}
	}
}

func TestFilesConfigDoesNotInjectCompletedActionLoggerEnvironment(t *testing.T) {
	worker := generatedWorker("worker-files", "buildbarn")
	worker.Spec.Config.Generated = nil
	worker.Spec.Config.Files = &bbv1.FilesConfigSpec{ConfigMapName: customWorkerConfig}
	container := workerContainer(worker, resolvedConfig{}, "/worker", "/storage-worker-cas")
	for _, env := range container.Env {
		if env.Name == bbcalAddressEnvName {
			t.Fatal("files config unexpectedly received a generated logger address")
		}
	}
	wantEnv := corev1.EnvVar{Name: bbcalAddressEnvName, Value: "cal.custom:50091"}
	worker.Spec.Worker.Env = []corev1.EnvVar{wantEnv}
	assertLoggerEnv(t, workerContainer(worker, resolvedConfig{}, "/worker", "/storage-worker-cas"), wantEnv)
}

func assertLoggerEnv(t *testing.T, container corev1.Container, want corev1.EnvVar) {
	t.Helper()
	count := 0
	for _, env := range container.Env {
		if env.Name == bbcalAddressEnvName {
			count++
			if !reflect.DeepEqual(env, want) {
				t.Errorf("logger env = %#v, want %#v", env, want)
			}
		}
	}
	if count != 1 {
		t.Errorf("got %d logger env entries, want exactly one", count)
	}
}
