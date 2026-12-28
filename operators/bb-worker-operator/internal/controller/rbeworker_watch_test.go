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
	"fmt"
	"slices"
	"testing"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrlconfig "sigs.k8s.io/controller-runtime/pkg/config"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	bbv1 "hermetiq.com/bb-worker/api/v1"
)

const watchTimeout = 10 * time.Second

func TestReferencedConfigMapsCoversBothConfigModes(t *testing.T) {
	generated := generatedWorker("w", "ns")
	if got := referencedConfigMaps(generated); !slices.Equal(got, []string{testCommonConfigMapName}) {
		t.Errorf("generated mode references %v, want the common ConfigMap", got)
	}

	files := generatedWorker("w", "ns")
	files.Spec.Config.Generated = nil
	files.Spec.Config.Files = &bbv1.FilesConfigSpec{ConfigMapName: customWorkerConfig}
	if got := referencedConfigMaps(files); !slices.Equal(got, []string{customWorkerConfig}) {
		t.Errorf("files mode references %v, want the files ConfigMap", got)
	}
}

// These specs run the reconciler through a real manager, so they cover the
// watches registered by SetupWithManager rather than calling Reconcile directly.
var _ = Describe("RbeWorker watches", func() {
	var namespace string
	ctx := context.Background()

	BeforeEach(func() {
		namespace = fmt.Sprintf("rbeworker-watch-%d", time.Now().UnixNano())
		Expect(k8sClient.Create(ctx, &corev1.Namespace{
			Name: namespace,
		})).To(Succeed())
		DeferCleanup(startManager(namespace))
	})

	AfterEach(func() {
		Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, &corev1.Namespace{
			Name: namespace,
		}))).To(Succeed())
	})

	It("reconciles a worker when its common ConfigMap appears and when it changes", func() {
		worker := generatedWorker("worker-watched", namespace)
		Expect(k8sClient.Create(ctx, worker)).To(Succeed())
		key := types.NamespacedName{Name: worker.Name, Namespace: namespace}

		Eventually(func(g Gomega) {
			stored := &bbv1.RbeWorker{}
			g.Expect(k8sClient.Get(ctx, key, stored)).To(Succeed())
			configReady := meta.FindStatusCondition(stored.Status.Conditions, conditionConfigReady)
			g.Expect(configReady).NotTo(BeNil())
			g.Expect(configReady.Reason).To(Equal("CommonConfigMapMissing"))
		}, watchTimeout).Should(Succeed())

		createCommonConfigMap(ctx, namespace)
		deployment := &appsv1.Deployment{}
		Eventually(func() error {
			return k8sClient.Get(ctx, key, deployment)
		}, watchTimeout).Should(Succeed(), "creating the common ConfigMap must unblock the worker")
		hash := deployment.Spec.Template.Annotations[configHashAnnotation]
		Expect(hash).NotTo(BeEmpty())

		common := getConfigMap(ctx, namespace, testCommonConfigMapName)
		common.Data[commonLibsonnetKey] = "{ edited: true }"
		Expect(k8sClient.Update(ctx, common)).To(Succeed())
		Eventually(func(g Gomega) {
			g.Expect(k8sClient.Get(ctx, key, deployment)).To(Succeed())
			g.Expect(deployment.Spec.Template.Annotations[configHashAnnotation]).NotTo(Equal(hash))
		}, watchTimeout).Should(Succeed(), "editing the common ConfigMap must roll the pod template")
	})
})

// startManager runs the RbeWorker controller against envtest, caching only
// namespace so it leaves objects from other specs alone. It returns a function
// that stops the manager and waits for it to exit.
func startManager(namespace string) func() {
	skipNameValidation := true
	mgr, err := ctrl.NewManager(cfg, ctrl.Options{
		Scheme:                 k8sClient.Scheme(),
		Metrics:                metricsserver.Options{BindAddress: "0"},
		HealthProbeBindAddress: "0",
		Cache:                  cache.Options{DefaultNamespaces: map[string]cache.Config{namespace: {}}},
		// Each spec starts its own manager, and controller names must otherwise
		// be unique per process.
		Controller: ctrlconfig.Controller{SkipNameValidation: &skipNameValidation},
	})
	Expect(err).NotTo(HaveOccurred())
	Expect((&RbeWorkerReconciler{
		Client: mgr.GetClient(),
		Scheme: mgr.GetScheme(),
	}).SetupWithManager(mgr)).To(Succeed())

	mgrCtx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer GinkgoRecover()
		defer close(done)
		Expect(mgr.Start(mgrCtx)).To(Succeed())
	}()
	return func() {
		stop()
		Eventually(done, watchTimeout).Should(BeClosed())
	}
}
