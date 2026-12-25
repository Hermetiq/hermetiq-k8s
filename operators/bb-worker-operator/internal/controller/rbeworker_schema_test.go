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
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/buildbarn/bb-remote-execution/pkg/proto/configuration/bb_runner"
	"github.com/buildbarn/bb-remote-execution/pkg/proto/configuration/bb_worker"
	"github.com/google/go-jsonnet"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	bbv1 "hermetiq.com/bb-worker/api/v1"
)

// cdcCommonLibsonnet is a minimal stand-in for the common.libsonnet that the
// Buildbarn chart publishes: the keys the embedded worker-common reads, in the
// content-defined chunking (CDC) shape, which is the only one the operator
// generates configuration for.
const (
	cdcCommonLibsonnet = `{
  blobstore: {
    contentAddressableStorage: {
      chunkStorage: {
        grpc: {
          client: {
            address: 'storage:8981',
          },
        },
      },
      chunkMappingStorage: {
        grpc: {
          client: {
            address: 'storage:8981',
          },
        },
      },
      cdcParameterCache: {
        cacheSize: 1000,
        cacheDuration: '300s',
        cacheReplacementPolicy: 'LEAST_RECENTLY_USED',
      },
      chunkMappingCache: {
        cacheSize: 1000,
        cacheDuration: '300s',
        cacheReplacementPolicy: 'LEAST_RECENTLY_USED',
      },
      chunkCache: {
        cacheSize: 1000,
        cacheDuration: '300s',
        cacheReplacementPolicy: 'LEAST_RECENTLY_USED',
      },
    },
    actionCache: {
      completenessChecking: {
        backend: {
          grpc: {
            client: {
              address: 'storage:8981',
            },
          },
        },
        maximumTotalTreeSizeBytes: 256 * 1024 * 1024,
      },
    },
  },
  fileSystemAccessCache: {
    grpc: {
      client: {
        address: 'storage:8981',
      },
    },
  },
  portalUrl: 'http://portal:8082',
  maximumMessageSizeBytes: 10 * 1024 * 1024,
  global: {
    diagnosticsHttpServer: {
      httpServers: [{
        listenAddresses: [':9980'],
        authenticationPolicy: { allow: {} },
      }],
      enablePrometheus: true,
      enablePprof: true,
      enableActiveSpans: true,
    },
  },
}`
)

func TestGeneratedWorkerAndRunnerConfigsMatchBuildbarnSchemas(t *testing.T) {
	workerDesc := (&bb_worker.ApplicationConfiguration{}).ProtoReflect().Descriptor()
	runnerDesc := (&bb_runner.ApplicationConfiguration{}).ProtoReflect().Descriptor()

	fixtures := schemaTestFixtures(t)
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			workerJSON, runnerJSON := evaluateRenderedWorkerConfig(t, fixture.worker, cdcCommonLibsonnet)
			assertValidBuildbarnConfig(t, workerJSON, workerDesc, &bb_worker.ApplicationConfiguration{})
			assertValidBuildbarnConfig(t, runnerJSON, runnerDesc, &bb_runner.ApplicationConfiguration{})
		})
	}

	t.Run("reports all unknown fields across top-level and nested objects", func(t *testing.T) {
		invalidNested := `{
			"browserUrl": "http://browser:8080",
			"blobstore": {
				"contentAddressableStorage": {
					"chunkStorage": {
						"readCaching": {
							"fast": {
								"local": {
									"keyLocationMapOnBlockDevice": {},
									"blocksOnBlockDevice": {
										"dataIntegrityValidationCache": {}
									}
								}
							}
						}
					}
				}
			}
		}`
		nestedUnknown := collectUnknownProtoFields(t, invalidNested, workerDesc)
		for _, want := range []string{
			"browserUrl",
			"blobstore.contentAddressableStorage.chunkStorage.readCaching.fast.local.keyLocationMapOnBlockDevice",
			"blobstore.contentAddressableStorage.chunkStorage.readCaching.fast.local.blocksOnBlockDevice.dataIntegrityValidationCache",
		} {
			if !slices.Contains(nestedUnknown, want) {
				t.Fatalf("expected nested unknown fields %v to contain %q", nestedUnknown, want)
			}
		}
	})
}

// The operator generates CDC worker configuration only. A common.libsonnet
// from a pre-CDC Buildbarn chart must fail with a message that says so, not
// with a missing-field trace or a config the worker rejects at startup.
func TestGeneratedWorkerConfigRejectsNonCDCCommonLibsonnet(t *testing.T) {
	worker := schemaTestFixtures(t)[0].worker

	cases := []struct {
		name    string
		common  string
		wantErr string
	}{
		{
			name: "single-store contentAddressableStorage",
			common: strings.Replace(cdcCommonLibsonnet,
				"chunkStorage: {", "grpc: { client: { address: 'storage:8981' } },\n      unusedChunkStorage: {", 1),
			wantErr: "common.libsonnet is not a CDC Buildbarn configuration",
		},
		{
			name:    "chunkStorage without chunkMappingStorage",
			common:  strings.Replace(cdcCommonLibsonnet, "chunkMappingStorage: {", "unusedChunkMappingStorage: {", 1),
			wantErr: "common.libsonnet is not a CDC Buildbarn configuration",
		},
		{
			name:    "browserUrl instead of portalUrl",
			common:  strings.Replace(cdcCommonLibsonnet, "portalUrl: 'http://portal:8082'", "browserUrl: 'http://browser:8080'", 1),
			wantErr: "common.libsonnet has no portalUrl",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.common == cdcCommonLibsonnet {
				t.Fatalf("fixture for %q did not change the CDC common.libsonnet", tc.name)
			}
			err := evaluateRenderedWorkerErr(worker, tc.common)
			if err == nil {
				t.Fatalf("expected evaluation to fail for %s", tc.name)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.wantErr)
			}
		})
	}

	t.Run("accepts the CDC common.libsonnet", func(t *testing.T) {
		if err := evaluateRenderedWorkerErr(worker, cdcCommonLibsonnet); err != nil {
			t.Fatalf("CDC common.libsonnet must evaluate: %v", err)
		}
	})
}

type schemaFixture struct {
	name   string
	worker *bbv1.RbeWorker
}

func schemaTestFixtures(t *testing.T) []schemaFixture {
	t.Helper()

	concurrency := int32(8)
	inputDownload := int32(6)
	outputUpload := int32(8)
	sizeClass := int32(4)
	nativeMaxFileCount := int64(500000)
	nativeMaxSizeBytes := int64(20 * 1024 * 1024 * 1024)
	casKeyLocationMapBytes := int64(2 * 1024 * 1024 * 1024)
	casMaxGetAttempts := int32(16)
	casMaxPutAttempts := int32(64)
	casBlocksBytes := int64(32 * 1024 * 1024 * 1024)
	filePoolSize := int64(34359738368)
	maxFilePoolFiles := int64(200000)
	maxFilePoolBytes := int64(25769803776)
	maxBgTasks := int32(1024)
	bloomBits := int32(16)
	bloomMaxBytes := int64(131072)
	falseVal := false

	sampleFiles, err := filepath.Glob(filepath.Join("..", "..", "config", "samples", "bb_v1_rbeworker*.yaml"))
	if err != nil {
		t.Fatalf("glob sample files: %v", err)
	}
	if len(sampleFiles) == 0 {
		t.Fatal("expected sample RbeWorker files in config/samples/")
	}

	fixtures := make([]schemaFixture, 0, 4+len(sampleFiles))
	fixtures = append(fixtures,
		schemaFixture{
			name: "native-build-directory-default",
			worker: &bbv1.RbeWorker{
				Name:      "worker-native-default",
				Namespace: defaultServiceAccountName,
				Spec: bbv1.RbeWorkerSpec{
					Config: bbv1.WorkerConfigSpec{
						Generated: &bbv1.GeneratedConfigSpec{
							CommonConfigMapName: testCommonConfigMapName,
							PlatformProperties: []bbv1.PlatformProperty{
								{Name: "arch", Value: "amd64"},
							},
						},
					},
				},
			},
		},
		schemaFixture{
			name: "native-build-directory-custom-limits-and-paths",
			worker: &bbv1.RbeWorker{
				Name:      "worker-native-custom",
				Namespace: defaultServiceAccountName,
				Spec: bbv1.RbeWorkerSpec{
					Storage: bbv1.WorkerStorageSpec{
						WorkerMountPath: "/custom-worker",
						CASMountPath:    "/custom-cas",
					},
					Config: bbv1.WorkerConfigSpec{
						Generated: &bbv1.GeneratedConfigSpec{
							CommonConfigMapName:          testCommonConfigMapName,
							SchedulerAddress:             "custom-scheduler:8983",
							CompletedActionLoggerAddress: "bbcal-custom:8981",
							InstanceNamePrefix:           "tenant-a",
							SizeClass:                    &sizeClass,
							Concurrency:                  &concurrency,
							InputDownloadConcurrency:     &inputDownload,
							OutputUploadConcurrency:      &outputUpload,
							EnvironmentVariables: map[string]string{
								"CC": "clang",
							},
							PlatformProperties: []bbv1.PlatformProperty{
								{Name: platformPropertyPool, Value: "custom"},
							},
							NativeBuildDirectory: &bbv1.NativeBuildDirectorySpec{
								MaximumCacheFileCount: &nativeMaxFileCount,
								MaximumCacheSizeBytes: &nativeMaxSizeBytes,
							},
							CASCache: &bbv1.CASCacheSpec{
								KeyLocationMapSizeBytes:          &casKeyLocationMapBytes,
								KeyLocationMapMaximumGetAttempts: &casMaxGetAttempts,
								KeyLocationMapMaximumPutAttempts: &casMaxPutAttempts,
								BlocksSizeBytes:                  &casBlocksBytes,
							},
							Runner: bbv1.GeneratedRunnerConfigSpec{
								SetTmpdirEnvironmentVariable: &falseVal,
								RunCommandsAs: &bbv1.RunCommandsAsSpec{
									UserID:  65534,
									GroupID: 65534,
								},
							},
						},
					},
				},
			},
		},
		schemaFixture{
			name: "virtual-fuse-build-directory-basic",
			worker: &bbv1.RbeWorker{
				Name:      "worker-fuse-basic",
				Namespace: defaultServiceAccountName,
				Spec: bbv1.RbeWorkerSpec{
					Storage: bbv1.WorkerStorageSpec{
						FUSE: &bbv1.FUSESpec{},
					},
					Config: bbv1.WorkerConfigSpec{
						Generated: &bbv1.GeneratedConfigSpec{
							CommonConfigMapName: testCommonConfigMapName,
							VirtualBuildDirectory: &bbv1.VirtualBuildDirectorySpec{
								FilePoolPath:             "/custom-cas/file_pool",
								FilePoolSizeBytes:        filePoolSize,
								MaximumFilePoolFileCount: maxFilePoolFiles,
								MaximumFilePoolSizeBytes: maxFilePoolBytes,
							},
						},
					},
				},
			},
		},
		schemaFixture{
			name: "virtual-fuse-with-tunables-and-prefetch",
			worker: &bbv1.RbeWorker{
				Name:      "worker-fuse-tuned",
				Namespace: defaultServiceAccountName,
				Spec: bbv1.RbeWorkerSpec{
					Storage: bbv1.WorkerStorageSpec{
						FUSE: &bbv1.FUSESpec{},
					},
					Docker: bbv1.DockerSpec{
						Mode: bbv1.DockerModeDind,
						Dind: &bbv1.DindSpec{Image: "docker:27.3-dind"},
					},
					Config: bbv1.WorkerConfigSpec{
						Generated: &bbv1.GeneratedConfigSpec{
							CommonConfigMapName:          testCommonConfigMapName,
							CompletedActionLoggerAddress: "bbcal-custom:8981",
							Prefetching: &bbv1.PrefetchingSpec{
								BloomFilterBitsPerPath:      &bloomBits,
								BloomFilterMaximumSizeBytes: &bloomMaxBytes,
							},
							VirtualBuildDirectory: &bbv1.VirtualBuildDirectorySpec{
								FilePoolPath:             "/custom-cas/file_pool",
								FilePoolSizeBytes:        filePoolSize,
								MaximumFilePoolFileCount: maxFilePoolFiles,
								MaximumFilePoolSizeBytes: maxFilePoolBytes,
								FUSE: bbv1.VirtualBuildDirectoryFUSESpec{
									MaximumBackgroundTasks: &maxBgTasks,
									LinuxBackingDevInfoTunables: map[string]string{
										"max_ratio":    "10",
										"strict_limit": "0",
									},
								},
							},
						},
					},
				},
			},
		},
	)
	for _, samplePath := range sampleFiles {
		raw, err := os.ReadFile(samplePath)
		if err != nil {
			t.Fatalf("read sample %s: %v", samplePath, err)
		}
		worker := &bbv1.RbeWorker{}
		if err := yaml.Unmarshal(raw, worker); err != nil {
			t.Fatalf("unmarshal sample %s: %v", samplePath, err)
		}
		fixtures = append(fixtures, schemaFixture{
			name:   "sample-" + filepath.Base(samplePath),
			worker: worker,
		})
	}

	return fixtures
}

func evaluateRenderedWorkerConfig(t *testing.T, worker *bbv1.RbeWorker, commonLibsonnet string) (string, string) {
	t.Helper()

	workerKey := fmt.Sprintf("worker-%s.jsonnet", worker.Name)
	runnerKey := fmt.Sprintf("runner-%s.jsonnet", worker.Name)
	generatedData, err := renderGeneratedConfig(worker, workerKey, runnerKey, true)
	if err != nil {
		t.Fatalf("renderGeneratedConfig(%s): %v", worker.Name, err)
	}

	workerJSON := evaluateJsonnetConfig(t, workerKey, generatedData[workerKey], map[string]string{
		commonLibsonnetKey:       commonLibsonnet,
		generatedWorkerCommonKey: generatedData[generatedWorkerCommonKey],
	})
	runnerJSON := evaluateJsonnetConfig(t, runnerKey, generatedData[runnerKey], map[string]string{
		commonLibsonnetKey:       commonLibsonnet,
		generatedWorkerCommonKey: generatedData[generatedWorkerCommonKey],
	})
	return workerJSON, runnerJSON
}

// evaluateRenderedWorkerErr evaluates only the generated worker config against
// the given common.libsonnet and returns the evaluation error, for tests that
// expect one.
func evaluateRenderedWorkerErr(worker *bbv1.RbeWorker, commonLibsonnet string) error {
	workerKey := fmt.Sprintf("worker-%s.jsonnet", worker.Name)
	runnerKey := fmt.Sprintf("runner-%s.jsonnet", worker.Name)
	generatedData, err := renderGeneratedConfig(worker, workerKey, runnerKey, true)
	if err != nil {
		return err
	}
	_, err = evaluateJsonnet(workerKey, generatedData[workerKey], map[string]string{
		commonLibsonnetKey:       commonLibsonnet,
		generatedWorkerCommonKey: generatedData[generatedWorkerCommonKey],
	})
	return err
}

func evaluateJsonnet(filename, snippet string, imports map[string]string) (string, error) {
	vm := jsonnet.MakeVM()
	vm.ExtVar("POD_NAME", "pod-0")
	vm.ExtVar("NODE_NAME", "node-0")
	vm.ExtVar(bbcalAddressEnvName, "bbcal-ext:8981")
	vm.Importer(&memoryImporter{files: imports})
	return vm.EvaluateAnonymousSnippet(filename, snippet)
}

func evaluateJsonnetConfig(t *testing.T, filename, snippet string, imports map[string]string) string {
	t.Helper()

	rendered, err := evaluateJsonnet(filename, snippet, imports)
	if err != nil {
		t.Fatalf("evaluate %s: %v", filename, err)
	}
	return rendered
}

type memoryImporter struct {
	files map[string]string
}

func (m *memoryImporter) Import(importedFrom, importedPath string) (jsonnet.Contents, string, error) {
	base := filepath.Base(importedPath)
	if content, ok := m.files[base]; ok {
		return jsonnet.MakeContents(content), base, nil
	}
	return jsonnet.Contents{}, "", fmt.Errorf("import %q (from %q) not found", importedPath, importedFrom)
}

func assertValidBuildbarnConfig(t *testing.T, rawJSON string, desc protoreflect.MessageDescriptor, target proto.Message) {
	t.Helper()

	unknown := collectUnknownProtoFields(t, rawJSON, desc)
	if len(unknown) > 0 {
		t.Fatalf("unknown fields for %s: %s", desc.FullName(), strings.Join(unknown, ", "))
	}
	opts := protojson.UnmarshalOptions{DiscardUnknown: false}
	if err := opts.Unmarshal([]byte(rawJSON), target); err != nil {
		t.Fatalf("protojson.Unmarshal into %s failed: %v", desc.FullName(), err)
	}
}

func collectUnknownProtoFields(t *testing.T, rawJSON string, desc protoreflect.MessageDescriptor) []string {
	t.Helper()

	var root any
	if err := json.Unmarshal([]byte(rawJSON), &root); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	var unknown []string
	walkProtoJSONValue(root, desc, "", &unknown)
	return unknown
}

func walkProtoJSONValue(value any, desc protoreflect.MessageDescriptor, prefix string, unknown *[]string) {
	if desc == nil {
		return
	}
	fullName := string(desc.FullName())
	if fullName == "google.protobuf.Struct" || fullName == "google.protobuf.Value" || fullName == "google.protobuf.Any" {
		return
	}
	obj, ok := value.(map[string]any)
	if !ok {
		return
	}

	fields := desc.Fields()
	for key, child := range obj {
		fd := fields.ByJSONName(key)
		if fd == nil {
			fd = fields.ByTextName(key)
		}
		path := key
		if prefix != "" {
			path = prefix + "." + key
		}
		if fd == nil {
			*unknown = append(*unknown, path)
			continue
		}
		if fd.IsMap() {
			mapValDesc := fd.MapValue()
			if mapValDesc.Kind() == protoreflect.MessageKind {
				if childMap, ok := child.(map[string]any); ok {
					for mapKey, elem := range childMap {
						walkProtoJSONValue(elem, mapValDesc.Message(), path+"."+mapKey, unknown)
					}
				}
			}
			continue
		}
		if fd.IsList() {
			if fd.Kind() == protoreflect.MessageKind {
				if list, ok := child.([]any); ok {
					for i, elem := range list {
						walkProtoJSONValue(elem, fd.Message(), fmt.Sprintf("%s[%d]", path, i), unknown)
					}
				}
			}
			continue
		}
		if fd.Kind() == protoreflect.MessageKind {
			walkProtoJSONValue(child, fd.Message(), path, unknown)
		}
	}
}

var _ = Describe("RbeWorker Image Defaults", func() {
	var namespace string
	ctx := context.Background()

	BeforeEach(func() {
		namespace = fmt.Sprintf("rbeworker-images-%d", time.Now().UnixNano())
		Expect(k8sClient.Create(ctx, &corev1.Namespace{
			Name: namespace,
		})).To(Succeed())
	})

	AfterEach(func() {
		Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, &corev1.Namespace{
			Name: namespace,
		}))).To(Succeed())
	})

	It("falls back to workerImage and runnerInstallerImage from the common ConfigMap when omitted on RbeWorker", func() {
		Expect(k8sClient.Create(ctx, &corev1.ConfigMap{
			Name:      testCommonConfigMapName,
			Namespace: namespace,
			Data: map[string]string{
				commonLibsonnetKey:      "{}",
				workerImageKey:          "ghcr.io/buildbarn/bb-worker:from-configmap",
				runnerInstallerImageKey: "ghcr.io/buildbarn/bb-runner-installer:from-configmap",
			},
		})).To(Succeed())

		worker := generatedWorker("worker-default-images", namespace)
		worker.Spec.Images.Worker = ""
		worker.Spec.Images.RunnerInstaller = ""
		Expect(k8sClient.Create(ctx, worker)).To(Succeed())

		reconcileWorker(ctx, worker)

		deployment := getDeployment(ctx, namespace, worker.Name)
		Expect(containerNamed(deployment, workerName).Image).To(Equal("ghcr.io/buildbarn/bb-worker:from-configmap"))
		Expect(initContainerNamed(deployment, "bb-runner-installer").Image).To(Equal("ghcr.io/buildbarn/bb-runner-installer:from-configmap"))
	})

	It("prefers explicit RbeWorker images over ConfigMap defaults", func() {
		Expect(k8sClient.Create(ctx, &corev1.ConfigMap{
			Name:      testCommonConfigMapName,
			Namespace: namespace,
			Data: map[string]string{
				commonLibsonnetKey:      "{}",
				workerImageKey:          "ghcr.io/buildbarn/bb-worker:from-configmap",
				runnerInstallerImageKey: "ghcr.io/buildbarn/bb-runner-installer:from-configmap",
			},
		})).To(Succeed())

		worker := generatedWorker("worker-override-images", namespace)
		worker.Spec.Images.Worker = "ghcr.io/buildbarn/bb-worker:explicit"
		worker.Spec.Images.RunnerInstaller = "ghcr.io/buildbarn/bb-runner-installer:explicit"
		Expect(k8sClient.Create(ctx, worker)).To(Succeed())

		reconcileWorker(ctx, worker)

		deployment := getDeployment(ctx, namespace, worker.Name)
		Expect(containerNamed(deployment, workerName).Image).To(Equal("ghcr.io/buildbarn/bb-worker:explicit"))
		Expect(initContainerNamed(deployment, "bb-runner-installer").Image).To(Equal("ghcr.io/buildbarn/bb-runner-installer:explicit"))
	})

	It("reports SpecInvalid when neither the RbeWorker nor the ConfigMap sets worker image", func() {
		createCommonConfigMap(ctx, namespace)
		worker := generatedWorker("worker-missing-image", namespace)
		worker.Spec.Images.Worker = ""
		Expect(k8sClient.Create(ctx, worker)).To(Succeed())

		reconcileWorker(ctx, worker)

		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, types.NamespacedName{Name: worker.Name, Namespace: namespace}, &appsv1.Deployment{}))).To(BeTrue())
		stored := getWorker(ctx, namespace, worker.Name)
		configReady := meta.FindStatusCondition(stored.Status.Conditions, conditionConfigReady)
		Expect(configReady).NotTo(BeNil())
		Expect(configReady.Status).To(Equal(metav1.ConditionFalse))
		Expect(configReady.Reason).To(Equal(reasonSpecInvalid))
		Expect(configReady.Message).To(ContainSubstring("spec.images.worker is required"))
	})
})
