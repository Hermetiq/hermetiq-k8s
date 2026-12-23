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
	"os"
	"path/filepath"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	bbv1 "hermetiq.com/bb-worker/api/v1"
)

const (
	policyTestNamespace = "tenant-a"
	operatorNamespace   = "hermetiq"
	operatorSA          = "bb-worker-operator"
	extraImage          = "busybox"
	extraName           = "helper"
	clusterAuthName     = "dummy-cluster-auth"
	namespacedAuthName  = "tenant-prom-auth"
	dindImage           = "docker:27.3.1-dind"
)

func expectSpecInvalid(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("validateRbeWorkerSpec accepted the spec, want error containing %q", want)
	}
	notReady := &configNotReadyError{}
	if !errors.As(err, &notReady) || notReady.reason != reasonSpecInvalid {
		t.Fatalf("error = %v, want a %s configNotReadyError", err, reasonSpecInvalid)
	}
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %q, want substring %q", err.Error(), want)
	}
}

func expectValid(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("validateRbeWorkerSpec rejected the spec: %v", err)
	}
}

// The documented samples must keep working under the default (zero) policy:
// privileged worker containers, FUSE at /dev/fuse, dind and Sysbox.
func TestDefaultPolicyAcceptsSamples(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join("..", "..", "config", "samples", "bb_v1_rbeworker*.yaml"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("glob samples: %v (found %d)", err, len(paths))
	}
	for _, path := range paths {
		t.Run(filepath.Base(path), func(t *testing.T) {
			file, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = file.Close() }()
			worker := &bbv1.RbeWorker{}
			if err := utilyaml.NewYAMLOrJSONDecoder(file, 4096).Decode(worker); err != nil {
				t.Fatalf("decode %s: %v", path, err)
			}
			if worker.Kind != "RbeWorker" {
				t.Fatalf("%s is a %q, want RbeWorker", path, worker.Kind)
			}
			worker.Namespace = policyTestNamespace
			expectValid(t, validateRbeWorkerSpec(worker, SpecPolicy{}))
		})
	}
}

func TestPolicyRejectsOperatorServiceAccount(t *testing.T) {
	policy := SpecPolicy{
		OperatorServiceAccount: operatorSA,
		OperatorNamespace:      operatorNamespace,
		AllowedServiceAccounts: []string{policyWildcard},
	}
	worker := generatedWorker("worker-operator-sa", operatorNamespace)
	worker.Spec.Pod.ServiceAccountName = operatorSA
	expectSpecInvalid(t, validateRbeWorkerSpec(worker, policy), "operator's own ServiceAccount")

	// Explicitly listing it does not help either.
	policy.AllowedServiceAccounts = []string{operatorSA}
	expectSpecInvalid(t, validateRbeWorkerSpec(worker, policy), "operator's own ServiceAccount")

	// The same name in another namespace is a different ServiceAccount.
	other := generatedWorker("worker-same-name", policyTestNamespace)
	other.Spec.Pod.ServiceAccountName = operatorSA
	expectValid(t, validateRbeWorkerSpec(other, policy))

	// Without a known operator namespace, the name is refused everywhere.
	policy.OperatorNamespace = ""
	expectSpecInvalid(t, validateRbeWorkerSpec(other, policy), "operator's own ServiceAccount")

	// When the operator itself runs as "default", omitting serviceAccountName
	// in the operator's namespace resolves to "default" and must also be refused.
	defaultSAPolicy := SpecPolicy{
		OperatorServiceAccount: defaultServiceAccountName,
		OperatorNamespace:      operatorNamespace,
	}
	implicitDefaultInOperatorNS := generatedWorker("worker-implicit-default", operatorNamespace)
	expectSpecInvalid(t, validateRbeWorkerSpec(implicitDefaultInOperatorNS, defaultSAPolicy), "operator's own ServiceAccount")
	implicitDefaultElsewhere := generatedWorker("worker-implicit-default", policyTestNamespace)
	expectValid(t, validateRbeWorkerSpec(implicitDefaultElsewhere, defaultSAPolicy))
}

func TestPolicyGatesServiceAccounts(t *testing.T) {
	worker := generatedWorker("worker-sa", policyTestNamespace)
	worker.Spec.Pod.ServiceAccountName = "build-cache-writer"
	expectSpecInvalid(t, validateRbeWorkerSpec(worker, SpecPolicy{}), "--allowed-pod-service-accounts")
	expectValid(t, validateRbeWorkerSpec(worker, SpecPolicy{AllowedServiceAccounts: []string{"build-cache-writer"}}))
	expectValid(t, validateRbeWorkerSpec(worker, SpecPolicy{AllowedServiceAccounts: []string{policyWildcard}}))
	expectSpecInvalid(t, validateRbeWorkerSpec(worker, SpecPolicy{AllowedServiceAccounts: []string{"other"}}), "is not allowed")

	explicitDefault := generatedWorker("worker-default-sa", policyTestNamespace)
	explicitDefault.Spec.Pod.ServiceAccountName = defaultServiceAccountName
	expectValid(t, validateRbeWorkerSpec(explicitDefault, SpecPolicy{}))
}

func TestPolicyGatesServiceAccountTokenAutomount(t *testing.T) {
	worker := generatedWorker("worker-token", policyTestNamespace)
	worker.Spec.Pod.AutomountServiceAccountToken = boolPtr(true)
	expectSpecInvalid(t, validateRbeWorkerSpec(worker, SpecPolicy{}), "automountServiceAccountToken")
	expectValid(t, validateRbeWorkerSpec(worker, SpecPolicy{AllowedServiceAccounts: []string{defaultServiceAccountName}}))

	worker.Spec.Pod.AutomountServiceAccountToken = boolPtr(false)
	expectValid(t, validateRbeWorkerSpec(worker, SpecPolicy{}))
}

// A projected serviceAccountToken volume hands the pod a token for its
// ServiceAccount whatever automountServiceAccountToken says, so it is gated
// the same way in every volume field an RbeWorker can set.
func TestPolicyGatesProjectedServiceAccountTokens(t *testing.T) {
	projectedToken := func() corev1.VolumeSource {
		return corev1.VolumeSource{Projected: &corev1.ProjectedVolumeSource{Sources: []corev1.VolumeProjection{
			{ServiceAccountToken: &corev1.ServiceAccountTokenProjection{Path: "token"}},
		}}}
	}
	tests := []struct {
		name    string
		mutate  func(*bbv1.RbeWorker)
		wantErr string
	}{
		{
			name: "extra volume",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Pod.AutomountServiceAccountToken = boolPtr(false)
				w.Spec.Pod.ExtraVolumes = []corev1.Volume{{Name: "sa-token", VolumeSource: projectedToken()}}
			},
			wantErr: "spec.pod.extraVolumes[sa-token] projects a ServiceAccount token",
		},
		{
			name: "worker volume",
			mutate: func(w *bbv1.RbeWorker) {
				source := projectedToken()
				w.Spec.Storage.WorkerVolume = &source
			},
			wantErr: "spec.storage.workerVolume projects a ServiceAccount token",
		},
		{
			name: "cas volume",
			mutate: func(w *bbv1.RbeWorker) {
				source := projectedToken()
				w.Spec.Storage.CASVolume = &source
			},
			wantErr: "spec.storage.casVolume projects a ServiceAccount token",
		},
		{
			name: "dind storage volume",
			mutate: func(w *bbv1.RbeWorker) {
				source := projectedToken()
				w.Spec.Docker = bbv1.DockerSpec{Mode: bbv1.DockerModeDind, Dind: &bbv1.DindSpec{Image: dindImage, StorageVolume: &source}}
			},
			wantErr: "spec.docker.dind.storageVolume projects a ServiceAccount token",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			worker := generatedWorker("worker-projected-token", policyTestNamespace)
			tt.mutate(worker)
			expectSpecInvalid(t, validateRbeWorkerSpec(worker, SpecPolicy{}), tt.wantErr)
			expectSpecInvalid(t, validateRbeWorkerSpec(worker, SpecPolicy{}), "--allowed-pod-service-accounts")
			expectValid(t, validateRbeWorkerSpec(worker, SpecPolicy{AllowedServiceAccounts: []string{defaultServiceAccountName}}))
		})
	}

	// The operator's own ServiceAccount stays refused even when a token is
	// only projected and the account name is allowlisted.
	own := generatedWorker("worker-projected-own", operatorNamespace)
	own.Spec.Pod.ServiceAccountName = operatorSA
	own.Spec.Pod.ExtraVolumes = []corev1.Volume{{Name: "sa-token", VolumeSource: projectedToken()}}
	expectSpecInvalid(t, validateRbeWorkerSpec(own, SpecPolicy{
		OperatorServiceAccount: operatorSA, OperatorNamespace: operatorNamespace,
		AllowedServiceAccounts: []string{policyWildcard},
	}), "operator's own ServiceAccount")

	// Projected volumes without a token source stay allowed.
	plain := generatedWorker("worker-projected-configmap", policyTestNamespace)
	plain.Spec.Pod.ExtraVolumes = []corev1.Volume{{Name: "cfg",
		Projected: &corev1.ProjectedVolumeSource{Sources: []corev1.VolumeProjection{
			{ConfigMap: &corev1.ConfigMapProjection{Name: "cfg"}},
		}}}}
	expectValid(t, validateRbeWorkerSpec(plain, SpecPolicy{}))
}

func TestPolicyGatesPrivilegedExtraContainers(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*bbv1.RbeWorker)
		want   string
	}{
		{
			name: "privileged sidecar",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Pod.ExtraContainers = []corev1.Container{{Name: extraName, Image: extraImage, SecurityContext: privilegedSecurityContext()}}
			},
			want: `spec.pod.extraContainers "helper" must not be privileged`,
		},
		{
			name: "privileged init container",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Pod.ExtraInitContainers = []corev1.Container{{Name: "setup", Image: extraImage, SecurityContext: privilegedSecurityContext()}}
			},
			want: `spec.pod.extraInitContainers "setup" must not be privileged`,
		},
		{
			name: "added capability",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Pod.ExtraContainers = []corev1.Container{{
					Name:  extraName,
					Image: extraImage,
					SecurityContext: &corev1.SecurityContext{
						Capabilities: &corev1.Capabilities{Add: []corev1.Capability{"SYS_ADMIN"}},
					},
				}}
			},
			want: "must not add Linux capabilities",
		},
		{
			name: "unmasked procMount on sidecar",
			mutate: func(w *bbv1.RbeWorker) {
				unmasked := corev1.UnmaskedProcMount
				w.Spec.Pod.ExtraContainers = []corev1.Container{{
					Name:            extraName,
					Image:           extraImage,
					SecurityContext: &corev1.SecurityContext{ProcMount: &unmasked},
				}}
			},
			want: `spec.pod.extraContainers "helper" must not set procMount "Unmasked"`,
		},
		{
			name: "unmasked procMount on init container",
			mutate: func(w *bbv1.RbeWorker) {
				unmasked := corev1.UnmaskedProcMount
				w.Spec.Pod.ExtraInitContainers = []corev1.Container{{
					Name:            "setup",
					Image:           extraImage,
					SecurityContext: &corev1.SecurityContext{ProcMount: &unmasked},
				}}
			},
			want: `spec.pod.extraInitContainers "setup" must not set procMount "Unmasked"`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			worker := generatedWorker("worker-extra", policyTestNamespace)
			tc.mutate(worker)
			expectSpecInvalid(t, validateRbeWorkerSpec(worker, SpecPolicy{}), tc.want)
			expectValid(t, validateRbeWorkerSpec(worker, SpecPolicy{AllowPrivilegedExtraContainers: true}))
		})
	}

	t.Run("unprivileged sidecar", func(t *testing.T) {
		defaultProcMount := corev1.DefaultProcMount
		worker := generatedWorker("worker-extra", policyTestNamespace)
		worker.Spec.Pod.ExtraContainers = []corev1.Container{{
			Name:  extraName,
			Image: extraImage,
			SecurityContext: &corev1.SecurityContext{
				Privileged:   boolPtr(false),
				Capabilities: &corev1.Capabilities{},
				ProcMount:    &defaultProcMount,
			},
		}}
		expectValid(t, validateRbeWorkerSpec(worker, SpecPolicy{}))
	})

	t.Run("built-in and pool containers stay allowed", func(t *testing.T) {
		worker := generatedWorker("worker-builtin", policyTestNamespace)
		worker.Spec.Worker.SecurityContext = privilegedSecurityContext()
		worker.Spec.Runner.SecurityContext = privilegedSecurityContext()
		worker.Spec.Storage.FUSE = &bbv1.FUSESpec{}
		worker.Spec.Docker = bbv1.DockerSpec{Mode: bbv1.DockerModeDind, Dind: &bbv1.DindSpec{Image: dindImage}}
		expectValid(t, validateRbeWorkerSpec(worker, SpecPolicy{}))
	})
}

func TestPolicyGatesHostPathVolumes(t *testing.T) {
	hostPath := func(path string) corev1.VolumeSource {
		directory := corev1.HostPathDirectory
		return corev1.VolumeSource{HostPath: &corev1.HostPathVolumeSource{Path: path, Type: &directory}}
	}
	const ssd = "/mnt/stateful_partition/kube-ephemeral-ssd"
	allowSSD := SpecPolicy{AllowedHostPathPrefixes: []string{ssd + "/"}}

	tests := []struct {
		name          string
		mutate        func(*bbv1.RbeWorker)
		policy        SpecPolicy
		wantErr       string
		alwaysInvalid bool
	}{
		{
			name: "extra volume at node root",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Pod.ExtraVolumes = []corev1.Volume{{Name: "root", VolumeSource: hostPath("/")}}
			},
			wantErr: `spec.pod.extraVolumes[root].hostPath.path "/"`,
		},
		{
			name: "cas volume on hostPath",
			mutate: func(w *bbv1.RbeWorker) {
				source := hostPath(ssd + "/cas")
				w.Spec.Storage.CASVolume = &source
			},
			wantErr: "spec.storage.casVolume.hostPath.path",
		},
		{
			name: "worker volume on hostPath",
			mutate: func(w *bbv1.RbeWorker) {
				source := hostPath("/var/lib/kubelet")
				w.Spec.Storage.WorkerVolume = &source
			},
			policy:  allowSSD,
			wantErr: "spec.storage.workerVolume.hostPath.path",
		},
		{
			name: "fuse path elsewhere",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Storage.FUSE = &bbv1.FUSESpec{Path: "/etc", Type: corev1.HostPathDirectory}
			},
			wantErr: `spec.storage.fuse.path "/etc"`,
		},
		{
			name: "fuse non-CharDevice type at /dev/fuse",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Storage.FUSE = &bbv1.FUSESpec{Path: defaultFUSEDevicePath, Type: corev1.HostPathDirectoryOrCreate}
			},
			wantErr: `spec.storage.fuse.type "DirectoryOrCreate" at /dev/fuse`,
		},
		{
			name: "traversal out of an allowed prefix",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Pod.ExtraVolumes = []corev1.Volume{{Name: "escape", VolumeSource: hostPath(ssd + "/../../../etc")}}
			},
			policy:        allowSSD,
			wantErr:       "spec.pod.extraVolumes[escape].hostPath.path",
			alwaysInvalid: true,
		},
		{
			name: "traversal into an allowed prefix",
			mutate: func(w *bbv1.RbeWorker) {
				hopPath := "/var/symlink/../../" + strings.TrimPrefix(ssd, "/") + "/cas"
				w.Spec.Pod.ExtraVolumes = []corev1.Volume{{Name: "symlink-hop", VolumeSource: hostPath(hopPath)}}
			},
			policy:        allowSSD,
			wantErr:       "must not contain '..'",
			alwaysInvalid: true,
		},
		{
			name: "traversal into /dev/fuse",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Storage.FUSE = &bbv1.FUSESpec{Path: "/var/symlink/../dev/fuse", Type: corev1.HostPathCharDev}
			},
			wantErr:       `spec.storage.fuse.path "/var/symlink/../dev/fuse" must not contain '..'`,
			alwaysInvalid: true,
		},
		{
			name: "sibling of an allowed prefix",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Pod.ExtraVolumes = []corev1.Volume{{Name: "sibling", VolumeSource: hostPath(ssd + "-other")}}
			},
			policy:  allowSSD,
			wantErr: "spec.pod.extraVolumes[sibling]",
		},
		{
			name: "relative prefix is ignored",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Pod.ExtraVolumes = []corev1.Volume{{Name: "rel", VolumeSource: hostPath("/mnt/data")}}
			},
			policy:  SpecPolicy{AllowedHostPathPrefixes: []string{"mnt"}},
			wantErr: "spec.pod.extraVolumes[rel]",
		},
		{
			name: "dind storage volume at node root",
			mutate: func(w *bbv1.RbeWorker) {
				source := hostPath("/")
				w.Spec.Docker = bbv1.DockerSpec{Mode: bbv1.DockerModeDind, Dind: &bbv1.DindSpec{Image: dindImage, StorageVolume: &source}}
			},
			wantErr: `spec.docker.dind.storageVolume.hostPath.path "/"`,
		},
		{
			name: "dind storage volume outside allowed prefix",
			mutate: func(w *bbv1.RbeWorker) {
				source := hostPath("/var/lib/docker")
				w.Spec.Docker = bbv1.DockerSpec{Mode: bbv1.DockerModeDind, Dind: &bbv1.DindSpec{Image: dindImage, StorageVolume: &source}}
			},
			policy:  allowSSD,
			wantErr: "spec.docker.dind.storageVolume.hostPath.path",
		},
		{
			name: "dind storage volume under allowed prefix",
			mutate: func(w *bbv1.RbeWorker) {
				source := hostPath(ssd + "/docker")
				w.Spec.Docker = bbv1.DockerSpec{Mode: bbv1.DockerModeDind, Dind: &bbv1.DindSpec{Image: dindImage, StorageVolume: &source}}
			},
			policy: allowSSD,
		},
		{
			name: "dind storage volume on emptyDir",
			mutate: func(w *bbv1.RbeWorker) {
				source := corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}
				w.Spec.Docker = bbv1.DockerSpec{Mode: bbv1.DockerModeDind, Dind: &bbv1.DindSpec{Image: dindImage, StorageVolume: &source}}
			},
		},
		{
			name: "cas volume under allowed prefix",
			mutate: func(w *bbv1.RbeWorker) {
				source := hostPath(ssd + "/cas-hmq-ci")
				w.Spec.Storage.CASVolume = &source
			},
			policy: allowSSD,
		},
		{
			name: "allowed prefix itself",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Pod.ExtraVolumes = []corev1.Volume{{Name: "ssd", VolumeSource: hostPath(ssd)}}
			},
			policy: allowSSD,
		},
		{
			name: "directory containing .. in its name under allowed prefix",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Pod.ExtraVolumes = []corev1.Volume{{Name: "dots", VolumeSource: hostPath(ssd + "/..data")}}
			},
			policy: allowSSD,
		},
		{
			name:   "default fuse device",
			mutate: func(w *bbv1.RbeWorker) { w.Spec.Storage.FUSE = &bbv1.FUSESpec{} },
		},
		{
			name: "explicit fuse device",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Storage.FUSE = &bbv1.FUSESpec{
					Path:      defaultFUSEDevicePath,
					Type:      corev1.HostPathCharDev,
					MountPath: defaultFUSEDevicePath,
				}
			},
		},
		{
			name: "non-hostPath extra volume",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Pod.ExtraVolumes = []corev1.Volume{{Name: "scratch", EmptyDir: &corev1.EmptyDirVolumeSource{}}}
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			worker := generatedWorker("worker-hostpath", policyTestNamespace)
			tc.mutate(worker)
			err := validateRbeWorkerSpec(worker, tc.policy)
			if tc.wantErr == "" {
				expectValid(t, err)
				return
			}
			expectSpecInvalid(t, err, tc.wantErr)
			if tc.alwaysInvalid {
				expectSpecInvalid(t, validateRbeWorkerSpec(worker, SpecPolicy{AllowedHostPathPrefixes: []string{"/"}}), tc.wantErr)
				return
			}
			expectSpecInvalid(t, err, "--allowed-host-path-prefixes")
			expectValid(t, validateRbeWorkerSpec(worker, SpecPolicy{AllowedHostPathPrefixes: []string{"/"}}))
		})
	}
}

func TestPolicyGatesClusterTriggerAuthentications(t *testing.T) {
	autoscalingWorker := func() *bbv1.RbeWorker {
		worker := generatedWorker("worker-cta", policyTestNamespace)
		worker.Spec.Autoscaling = &bbv1.AutoscalingSpec{
			Enabled: true,
			Prometheus: bbv1.PrometheusAutoscalingSpec{
				ServerAddress: "http://victoriametrics:8428",
				Query:         "sum(queue)",
			},
		}
		return worker
	}
	clusterRef := &bbv1.KEDAAuthenticationRef{Name: clusterAuthName, Kind: clusterTriggerAuthenticationKind}

	t.Run("prometheus trigger", func(t *testing.T) {
		worker := autoscalingWorker()
		worker.Spec.Autoscaling.Prometheus.AuthenticationRef = clusterRef
		expectSpecInvalid(t, validateRbeWorkerSpec(worker, SpecPolicy{}), `spec.autoscaling.prometheus.authenticationRef references ClusterTriggerAuthentication "dummy-cluster-auth"`)
		expectSpecInvalid(t, validateRbeWorkerSpec(worker, SpecPolicy{AllowedClusterTriggerAuthentications: []string{"other"}}), "--allowed-cluster-trigger-authentications")
		expectValid(t, validateRbeWorkerSpec(worker, SpecPolicy{AllowedClusterTriggerAuthentications: []string{clusterAuthName}}))
		expectValid(t, validateRbeWorkerSpec(worker, SpecPolicy{AllowedClusterTriggerAuthentications: []string{policyWildcard}}))
	})

	t.Run("additional trigger", func(t *testing.T) {
		worker := autoscalingWorker()
		worker.Spec.Autoscaling.AdditionalTriggers = []bbv1.KEDATriggerSpec{
			{Type: "cpu", Metadata: map[string]string{"value": "50"}},
			{Type: "metrics-api", Metadata: map[string]string{"url": "http://example.invalid"}, AuthenticationRef: clusterRef},
		}
		expectSpecInvalid(t, validateRbeWorkerSpec(worker, SpecPolicy{}), "spec.autoscaling.additionalTriggers[1].authenticationRef")
		expectValid(t, validateRbeWorkerSpec(worker, SpecPolicy{AllowedClusterTriggerAuthentications: []string{clusterAuthName}}))
	})

	t.Run("namespaced TriggerAuthentication", func(t *testing.T) {
		worker := autoscalingWorker()
		worker.Spec.Autoscaling.Prometheus.AuthenticationRef = &bbv1.KEDAAuthenticationRef{Name: namespacedAuthName, Kind: "TriggerAuthentication"}
		worker.Spec.Autoscaling.AdditionalTriggers = []bbv1.KEDATriggerSpec{
			{Type: "prometheus", Metadata: map[string]string{"query": "up"}, AuthenticationRef: &bbv1.KEDAAuthenticationRef{Name: namespacedAuthName}},
		}
		expectValid(t, validateRbeWorkerSpec(worker, SpecPolicy{}))
	})

	t.Run("unrecognized kind or blank name fails closed", func(t *testing.T) {
		worker := autoscalingWorker()
		worker.Spec.Autoscaling.Prometheus.AuthenticationRef = &bbv1.KEDAAuthenticationRef{
			Name: clusterAuthName,
			Kind: "clustertriggerauthentication",
		}
		allowAll := SpecPolicy{AllowedClusterTriggerAuthentications: []string{policyWildcard}}
		expectSpecInvalid(t, validateRbeWorkerSpec(worker, allowAll),
			"must be TriggerAuthentication or ClusterTriggerAuthentication")

		worker.Spec.Autoscaling.Prometheus.AuthenticationRef = &bbv1.KEDAAuthenticationRef{
			Name: "   ",
			Kind: triggerAuthenticationKind,
		}
		expectSpecInvalid(t, validateRbeWorkerSpec(worker, SpecPolicy{}),
			"spec.autoscaling.prometheus.authenticationRef.name is required")
	})
}

func TestReconcilePolicyRejectsNewWorkerWithoutCreatingObjects(t *testing.T) {
	ctx := context.Background()
	scheme := nameConflictScheme(t)
	worker := conflictWorker(true)
	worker.Generation = 1
	worker.Spec.Pod.ServiceAccountName = "unallowed-sa"
	c := fake.NewClientBuilder().
		WithScheme(scheme).
		WithStatusSubresource(&bbv1.RbeWorker{}).
		WithObjects(worker, conflictCommonConfigMap()).
		Build()

	reconciler := &RbeWorkerReconciler{
		Client: c,
		Scheme: scheme,
		Policy: SpecPolicy{OperatorServiceAccount: operatorSA, OperatorNamespace: operatorNamespace},
	}
	result, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(worker)})
	if err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	if result.RequeueAfter != 0 {
		t.Errorf("RequeueAfter = %v, want 0", result.RequeueAfter)
	}

	for _, obj := range []client.Object{
		&corev1.ConfigMap{Name: conflictConfigMapName, Namespace: conflictNamespace},
		&appsv1.Deployment{Name: conflictWorkerName, Namespace: conflictNamespace},
	} {
		if err := c.Get(ctx, client.ObjectKeyFromObject(obj), obj); !apierrors.IsNotFound(err) {
			t.Errorf("%T %s should not be created, got err=%v", obj, obj.GetName(), err)
		}
	}
	scaledObject := &unstructured.Unstructured{}
	scaledObject.SetGroupVersionKind(kedaScaledObjectGVK)
	soKey := types.NamespacedName{Name: conflictWorkerName, Namespace: conflictNamespace}
	if err := c.Get(ctx, soKey, scaledObject); !apierrors.IsNotFound(err) {
		t.Errorf("ScaledObject should not be created, got err=%v", err)
	}

	stored := &bbv1.RbeWorker{}
	if err := c.Get(ctx, client.ObjectKeyFromObject(worker), stored); err != nil {
		t.Fatal(err)
	}
	if stored.Status.DeploymentName != "" || stored.Status.ConfigMapName != "" || stored.Status.ScaledObjectName != "" {
		t.Errorf("status names should stay empty on unapplied worker, got %+v", stored.Status)
	}
	for _, condType := range []string{conditionReady, conditionConfigReady} {
		cond := meta.FindStatusCondition(stored.Status.Conditions, condType)
		if cond == nil || cond.Status != metav1.ConditionFalse || cond.Reason != reasonSpecInvalid {
			t.Errorf("%s = %+v, want False/%s", condType, cond, reasonSpecInvalid)
		}
	}
}

func TestReconcilePolicyPreservesLiveObjectsOnInvalidUpdate(t *testing.T) {
	ctx := context.Background()
	scheme := nameConflictScheme(t)
	worker := conflictWorker(true)
	worker.Generation = 1
	c := fake.NewClientBuilder().
		WithScheme(scheme).
		WithStatusSubresource(&bbv1.RbeWorker{}).
		WithObjects(worker, conflictCommonConfigMap()).
		Build()
	reconciler := &RbeWorkerReconciler{Client: c, Scheme: scheme}

	if _, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(worker)}); err != nil {
		t.Fatalf("initial Reconcile: %v", err)
	}

	cmRef := &corev1.ConfigMap{Name: conflictConfigMapName, Namespace: conflictNamespace}
	deployRef := &appsv1.Deployment{Name: conflictWorkerName, Namespace: conflictNamespace}
	soRef := &unstructured.Unstructured{}
	soRef.SetGroupVersionKind(kedaScaledObjectGVK)
	soRef.SetName(conflictWorkerName)
	soRef.SetNamespace(conflictNamespace)

	cmBefore := storedJSON(t, c, freshCopy(cmRef))
	deployBefore := storedJSON(t, c, freshCopy(deployRef))
	soBefore := storedJSON(t, c, freshCopy(soRef))

	live := &bbv1.RbeWorker{}
	if err := c.Get(ctx, client.ObjectKeyFromObject(worker), live); err != nil {
		t.Fatal(err)
	}
	initialHash := live.Status.ConfigHash
	if initialHash == "" {
		t.Fatal("expected non-empty initial ConfigHash")
	}

	// Update the live RbeWorker to violate policy while also changing its
	// image and autoscaling auth: none of those changes may reach the cluster.
	live.Generation = 2
	live.Spec.Images.Worker = "ghcr.io/buildbarn/bb-worker:should-not-roll-out"
	directory := corev1.HostPathDirectory
	live.Spec.Pod.ExtraVolumes = []corev1.Volume{{
		Name:     "host-root",
		HostPath: &corev1.HostPathVolumeSource{Path: "/", Type: &directory},
	}}
	live.Spec.Autoscaling.Prometheus.AuthenticationRef = &bbv1.KEDAAuthenticationRef{
		Name: clusterAuthName,
		Kind: clusterTriggerAuthenticationKind,
	}
	if err := c.Update(ctx, live); err != nil {
		t.Fatal(err)
	}

	if _, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(worker)}); err != nil {
		t.Fatalf("update Reconcile: %v", err)
	}

	for _, check := range []struct {
		name   string
		obj    client.Object
		before string
	}{
		{kindConfigMap, cmRef, cmBefore},
		{kindDeployment, deployRef, deployBefore},
		{kindScaledObject, soRef, soBefore},
	} {
		if after := storedJSON(t, c, freshCopy(check.obj)); after != check.before {
			t.Fatalf("%s changed on SpecInvalid update\nbefore: %s\nafter:  %s", check.name, check.before, after)
		}
	}

	afterWorker := &bbv1.RbeWorker{}
	if err := c.Get(ctx, client.ObjectKeyFromObject(worker), afterWorker); err != nil {
		t.Fatal(err)
	}
	if afterWorker.Status.ObservedGeneration != 2 ||
		afterWorker.Status.DeploymentName != conflictWorkerName ||
		afterWorker.Status.ConfigMapName != conflictConfigMapName ||
		afterWorker.Status.ScaledObjectName != conflictWorkerName ||
		afterWorker.Status.ConfigHash != initialHash {
		t.Errorf("unexpected status after SpecInvalid update: %+v", afterWorker.Status)
	}
	for _, condType := range []string{conditionReady, conditionConfigReady} {
		cond := meta.FindStatusCondition(afterWorker.Status.Conditions, condType)
		if cond == nil || cond.Status != metav1.ConditionFalse || cond.Reason != reasonSpecInvalid {
			t.Errorf("%s = %+v, want False/%s", condType, cond, reasonSpecInvalid)
		}
	}
}
