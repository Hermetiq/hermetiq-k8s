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

package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"os"
	pathpkg "path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	// Import all Kubernetes client auth plugins (e.g. Azure, GCP, OIDC, etc.)
	// to ensure that exec-entrypoint and run can make use of them.
	_ "k8s.io/client-go/plugin/pkg/client/auth"

	bqs "github.com/buildbarn/bb-remote-execution/pkg/proto/buildqueuestate"
	zaplib "go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	"k8s.io/apimachinery/pkg/util/validation"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	zaplog "sigs.k8s.io/controller-runtime/pkg/log/zap"
	"sigs.k8s.io/controller-runtime/pkg/metrics/filters"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/controller-runtime/pkg/webhook"

	bbv1 "hermetiq.com/bb-worker/api/v1"
	"hermetiq.com/bb-worker/internal/controller"
	"hermetiq.com/bb-worker/internal/telemetry"
	// +kubebuilder:scaffold:imports
)

var (
	scheme   = runtime.NewScheme()
	setupLog = ctrl.Log.WithName("setup")
)

func init() {
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))

	utilruntime.Must(bbv1.AddToScheme(scheme))
	// +kubebuilder:scaffold:scheme
}

// nolint:gocyclo
func main() {
	var metricsAddr, queueStateAddress, queueStateTLSDir string
	var metricsCertPath, metricsCertName, metricsCertKey string
	var webhookCertPath, webhookCertName, webhookCertKey string
	var enableLeaderElection, replacementOnly bool
	var probeAddr string
	var secureMetrics bool
	var enableHTTP2 bool
	var tlsOpts []func(*tls.Config)
	watchNamespace := os.Getenv("WATCH_NAMESPACE")
	otelEndpoint := os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT")
	otelServiceName := envDefault("OTEL_SERVICE_NAME", "bb-worker-operator")
	otelResourceAttributes := os.Getenv("OTEL_RESOURCE_ATTRIBUTES")
	otelMetricsEnabled := envBool("OTEL_METRICS_ENABLED", otelEndpoint != "")
	otelLogsEnabled := envBool("OTEL_LOGS_ENABLED", false)
	otelInsecure := envBool("OTEL_EXPORTER_OTLP_INSECURE", false)
	operatorServiceAccount := os.Getenv("POD_SERVICE_ACCOUNT")
	operatorNamespace := os.Getenv("POD_NAMESPACE")
	allowedPodServiceAccounts := os.Getenv("ALLOWED_POD_SERVICE_ACCOUNTS")
	allowPrivilegedExtraContainers := envBool("ALLOW_PRIVILEGED_EXTRA_CONTAINERS", false)
	allowedHostPathPrefixes := os.Getenv("ALLOWED_HOST_PATH_PREFIXES")
	allowedClusterTriggerAuthentications := os.Getenv("ALLOWED_CLUSTER_TRIGGER_AUTHENTICATIONS")
	flag.BoolVar(&replacementOnly, "worker-replacement-only", false,
		"Use BuildQueueState for manual replacements without enabling scale-down protection.")
	flag.StringVar(&queueStateAddress, "build-queue-state-address", "",
		"BuildQueueState host:port for worker replacement and optional scale-down protection.")
	flag.StringVar(&queueStateTLSDir, "build-queue-state-tls-dir", "",
		"Directory with ca.crt, tls.crt and tls.key for mutual TLS to BuildQueueState.")
	flag.StringVar(&metricsAddr, "metrics-bind-address", "0", "The address the metrics endpoint binds to. "+
		"Use :8443 for HTTPS or :8080 for HTTP, or leave as 0 to disable the metrics service.")
	flag.StringVar(&probeAddr, "health-probe-bind-address", ":8081", "The address the probe endpoint binds to.")
	flag.BoolVar(&enableLeaderElection, "leader-elect", false,
		"Enable leader election for controller manager. "+
			"Enabling this will ensure there is only one active controller manager.")
	flag.BoolVar(&secureMetrics, "metrics-secure", true,
		"If set, the metrics endpoint is served securely via HTTPS. Use --metrics-secure=false to use HTTP instead.")
	flag.StringVar(&webhookCertPath, "webhook-cert-path", "", "The directory that contains the webhook certificate.")
	flag.StringVar(&webhookCertName, "webhook-cert-name", "tls.crt", "The name of the webhook certificate file.")
	flag.StringVar(&webhookCertKey, "webhook-cert-key", "tls.key", "The name of the webhook key file.")
	flag.StringVar(&metricsCertPath, "metrics-cert-path", "",
		"The directory that contains the metrics server certificate.")
	flag.StringVar(&metricsCertName, "metrics-cert-name", "tls.crt", "The name of the metrics server certificate file.")
	flag.StringVar(&metricsCertKey, "metrics-cert-key", "tls.key", "The name of the metrics server key file.")
	flag.BoolVar(&enableHTTP2, "enable-http2", false,
		"If set, HTTP/2 will be enabled for the metrics and webhook servers")
	flag.StringVar(&watchNamespace, "watch-namespace", watchNamespace,
		"Namespace to watch. Leave empty to watch all namespaces. Also configurable with WATCH_NAMESPACE.")
	flag.BoolVar(&otelMetricsEnabled, "otel-metrics-enabled", otelMetricsEnabled,
		"Enable OTLP gRPC export for operator-owned metrics.")
	flag.BoolVar(&otelLogsEnabled, "otel-logs-enabled", otelLogsEnabled,
		"Enable OTLP gRPC export for operator logs. Kubernetes stdout/stderr logging remains enabled.")
	flag.StringVar(&otelEndpoint, "otel-endpoint", otelEndpoint,
		"OTLP gRPC endpoint. Also configurable with OTEL_EXPORTER_OTLP_ENDPOINT.")
	flag.BoolVar(&otelInsecure, "otel-insecure", otelInsecure,
		"Disable OTLP gRPC transport security. Also configurable with OTEL_EXPORTER_OTLP_INSECURE.")
	flag.StringVar(&otelServiceName, "otel-service-name", otelServiceName,
		"OTEL service.name resource attribute.")
	flag.StringVar(&otelResourceAttributes, "otel-resource-attributes", otelResourceAttributes,
		"Comma-separated OTEL resource attributes, for example service.namespace=buildbarn,deployment.environment=prod.")
	flag.StringVar(&operatorServiceAccount, "operator-service-account", operatorServiceAccount,
		"The operator's own ServiceAccount name, which RbeWorker pods may never use. Also configurable with "+
			"POD_SERVICE_ACCOUNT. Read from the in-cluster ServiceAccount token when empty.")
	flag.StringVar(&operatorNamespace, "operator-namespace", operatorNamespace,
		"The namespace of the operator's ServiceAccount. Also configurable with POD_NAMESPACE.")
	flag.StringVar(&allowedPodServiceAccounts, "allowed-pod-service-accounts", allowedPodServiceAccounts,
		"Comma-separated ServiceAccount names RbeWorker pods may run as besides default, and whose token they may "+
			"mount with automountServiceAccountToken: true or a projected serviceAccountToken volume. * allows any. "+
			"Also configurable with ALLOWED_POD_SERVICE_ACCOUNTS.")
	flag.BoolVar(&allowPrivilegedExtraContainers, "allow-privileged-extra-containers", allowPrivilegedExtraContainers,
		"Allow privileged mode and added capabilities in spec.pod.extraContainers and extraInitContainers. "+
			"Also configurable with ALLOW_PRIVILEGED_EXTRA_CONTAINERS.")
	flag.StringVar(&allowedHostPathPrefixes, "allowed-host-path-prefixes", allowedHostPathPrefixes,
		"Comma-separated absolute node paths that RbeWorker hostPath volumes may use, including storage volumes "+
			"and a FUSE path other than /dev/fuse. Also configurable with ALLOWED_HOST_PATH_PREFIXES.")
	flag.StringVar(&allowedClusterTriggerAuthentications, "allowed-cluster-trigger-authentications",
		allowedClusterTriggerAuthentications,
		"Comma-separated KEDA ClusterTriggerAuthentication names RbeWorker triggers may reference. * allows any. "+
			"Also configurable with ALLOWED_CLUSTER_TRIGGER_AUTHENTICATIONS.")
	opts := zaplog.Options{
		Development: false,
	}
	opts.BindFlags(flag.CommandLine)
	flag.Parse()

	telemetryProvider, telemetryErr := telemetry.Setup(context.Background(), telemetry.Options{
		MetricsEnabled:     otelMetricsEnabled,
		LogsEnabled:        otelLogsEnabled,
		Endpoint:           otelEndpoint,
		Insecure:           otelInsecure,
		ServiceName:        otelServiceName,
		ResourceAttributes: otelResourceAttributes,
	})
	if telemetryErr == nil && telemetryProvider.LogCore() != nil {
		opts.ZapOpts = append(opts.ZapOpts, zaplib.WrapCore(func(core zapcore.Core) zapcore.Core {
			return zapcore.NewTee(core, telemetryProvider.LogCore())
		}))
	}

	ctrl.SetLogger(zaplog.New(zaplog.UseFlagOptions(&opts)))
	if telemetryErr != nil {
		setupLog.Error(telemetryErr, "Failed to initialize telemetry")
		os.Exit(1)
	}
	shutdownTelemetry := func() {
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer shutdownCancel()
		if err := telemetryProvider.Shutdown(shutdownCtx); err != nil {
			setupLog.Error(err, "Failed to shut down telemetry")
		}
	}
	defer shutdownTelemetry()

	// if the enable-http2 flag is false (the default), http/2 should be disabled
	// due to its vulnerabilities. More specifically, disabling http/2 will
	// prevent from being vulnerable to the HTTP/2 Stream Cancellation and
	// Rapid Reset CVEs. For more information see:
	// - https://github.com/advisories/GHSA-qppj-fm5r-hxr3
	// - https://github.com/advisories/GHSA-4374-p667-p6c8
	disableHTTP2 := func(c *tls.Config) {
		setupLog.Info("Disabling HTTP/2")
		c.NextProtos = []string{"http/1.1"}
	}

	if !enableHTTP2 {
		tlsOpts = append(tlsOpts, disableHTTP2)
	}

	// Initial webhook TLS options
	webhookTLSOpts := tlsOpts
	webhookServerOptions := webhook.Options{
		TLSOpts: webhookTLSOpts,
	}

	if len(webhookCertPath) > 0 {
		setupLog.Info("Initializing webhook certificate watcher using provided certificates",
			"webhook-cert-path", webhookCertPath, "webhook-cert-name", webhookCertName, "webhook-cert-key", webhookCertKey)

		webhookServerOptions.CertDir = webhookCertPath
		webhookServerOptions.CertName = webhookCertName
		webhookServerOptions.KeyName = webhookCertKey
	}

	webhookServer := webhook.NewServer(webhookServerOptions)

	// Metrics endpoint is enabled in 'config/default/kustomization.yaml'. The Metrics options configure the server.
	// More info:
	// - https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.24.1/pkg/metrics/server
	// - https://book.kubebuilder.io/reference/metrics.html
	metricsServerOptions := metricsserver.Options{
		BindAddress:   metricsAddr,
		SecureServing: secureMetrics,
		TLSOpts:       tlsOpts,
	}

	if secureMetrics {
		// FilterProvider is used to protect the metrics endpoint with authn/authz.
		// These configurations ensure that only authorized users and service accounts
		// can access the metrics endpoint. The RBAC are configured in 'config/rbac/kustomization.yaml'. More info:
		// https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.24.1/pkg/metrics/filters#WithAuthenticationAndAuthorization
		metricsServerOptions.FilterProvider = filters.WithAuthenticationAndAuthorization
	}

	// If the certificate is not specified, controller-runtime will automatically
	// generate self-signed certificates for the metrics server. While convenient for development and testing,
	// this setup is not recommended for production.
	//
	// TODO(user): If you enable certManager, uncomment the following lines:
	// - [METRICS-WITH-CERTS] at config/default/kustomization.yaml to generate and use certificates
	// managed by cert-manager for the metrics server.
	// - [PROMETHEUS-WITH-CERTS] at config/prometheus/kustomization.yaml for TLS certification.
	if len(metricsCertPath) > 0 {
		setupLog.Info("Initializing metrics certificate watcher using provided certificates",
			"metrics-cert-path", metricsCertPath, "metrics-cert-name", metricsCertName, "metrics-cert-key", metricsCertKey)

		metricsServerOptions.CertDir = metricsCertPath
		metricsServerOptions.CertName = metricsCertName
		metricsServerOptions.KeyName = metricsCertKey
	}

	cacheOptions, err := cacheOptionsForWatchNamespace(watchNamespace)
	if err != nil {
		setupLog.Error(err, "Invalid watch namespace")
		shutdownTelemetry()
		os.Exit(1)
	}
	if watchNamespace == "" {
		setupLog.Info("Manager will watch all Namespaces")
	} else {
		setupLog.Info("Manager will watch Namespace", "namespace", watchNamespace)
	}

	specPolicy, err := newSpecPolicy(operatorServiceAccount, operatorNamespace, allowedPodServiceAccounts,
		allowPrivilegedExtraContainers, allowedHostPathPrefixes, allowedClusterTriggerAuthentications)
	if err != nil {
		setupLog.Error(err, "Invalid RbeWorker policy")
		shutdownTelemetry()
		os.Exit(1)
	}
	if specPolicy.OperatorServiceAccount == "" {
		setupLog.Info("Operator ServiceAccount unknown; set --operator-service-account to keep RbeWorkers from using it")
	}
	setupLog.Info("RbeWorker policy",
		"operatorServiceAccount", specPolicy.OperatorServiceAccount,
		"operatorNamespace", specPolicy.OperatorNamespace,
		"allowedPodServiceAccounts", specPolicy.AllowedServiceAccounts,
		"allowPrivilegedExtraContainers", specPolicy.AllowPrivilegedExtraContainers,
		"allowedHostPathPrefixes", specPolicy.AllowedHostPathPrefixes,
		"allowedClusterTriggerAuthentications", specPolicy.AllowedClusterTriggerAuthentications)

	mgr, err := ctrl.NewManager(ctrl.GetConfigOrDie(), ctrl.Options{
		Scheme:                 scheme,
		Cache:                  cacheOptions,
		Metrics:                metricsServerOptions,
		WebhookServer:          webhookServer,
		HealthProbeBindAddress: probeAddr,
		// Serialize replacement requests across replicas, including rolling updates.
		LeaderElection:                enableLeaderElection || queueStateAddress != "",
		LeaderElectionID:              "51b526d5.hermetiq.com",
		LeaderElectionReleaseOnCancel: true,
	})
	if err != nil {
		setupLog.Error(err, "Failed to start manager")
		shutdownTelemetry()
		os.Exit(1)
	}

	conn, err := schedulerConnection(queueStateAddress, queueStateTLSDir)
	if err != nil {
		setupLog.Error(err, "Invalid BuildQueueState configuration")
		shutdownTelemetry()
		os.Exit(1)
	}
	if conn != nil {
		defer func() { _ = conn.Close() }()
		scheduler := bqs.NewBuildQueueStateClient(conn)
		if err := (&controller.RbeWorkerReplacementReconciler{
			Client: mgr.GetClient(), Reader: mgr.GetAPIReader(), Scheduler: scheduler,
		}).SetupWithManager(mgr); err != nil {
			setupLog.Error(err, "Failed to create worker replacement controller")
			shutdownTelemetry()
			os.Exit(1)
		}
		if !replacementOnly && metricsAddr != "0" {
			if err := controller.SetupScaleDownProtection(mgr, scheduler); err != nil {
				setupLog.Error(err, "Failed to create scale-down protection controller")
				shutdownTelemetry()
				os.Exit(1)
			}
			specPolicy.ScaleDownProtection = true
		}
	}

	if err := (&controller.RbeWorkerReconciler{
		WorkerReplacement: conn != nil,
		Client:            mgr.GetClient(),
		Scheme:            mgr.GetScheme(),
		Recorder:          telemetryProvider.Recorder(),
		Policy:            specPolicy,
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "rbeworker")
		shutdownTelemetry()
		os.Exit(1)
	}
	// +kubebuilder:scaffold:builder

	if err := mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		setupLog.Error(err, "Failed to set up health check")
		shutdownTelemetry()
		os.Exit(1)
	}
	if err := mgr.AddReadyzCheck("readyz", healthz.Ping); err != nil {
		setupLog.Error(err, "Failed to set up ready check")
		shutdownTelemetry()
		os.Exit(1)
	}

	setupLog.Info("Starting manager")
	if err := mgr.Start(ctrl.SetupSignalHandler()); err != nil {
		setupLog.Error(err, "Failed to run manager")
		shutdownTelemetry()
		os.Exit(1)
	}
}

func envDefault(name, fallback string) string {
	value := os.Getenv(name)
	if value == "" {
		return fallback
	}
	return value
}

func envBool(name string, fallback bool) bool {
	value, ok := os.LookupEnv(name)
	if !ok || value == "" {
		return fallback
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return fallback
	}
	return parsed
}

func cacheOptionsForWatchNamespace(namespace string) (cache.Options, error) {
	if namespace == "" {
		return cache.Options{}, nil
	}
	if errors := validation.IsDNS1123Label(namespace); len(errors) > 0 {
		return cache.Options{}, fmt.Errorf(
			"%q is not a valid Kubernetes namespace: %s", namespace, strings.Join(errors, ", "),
		)
	}

	return cache.Options{
		DefaultNamespaces: map[string]cache.Config{
			namespace: {},
		},
	}, nil
}

// inClusterTokenPath is where Kubernetes mounts the operator's own
// ServiceAccount token.
const inClusterTokenPath = "/var/run/secrets/kubernetes.io/serviceaccount/token"

func newSpecPolicy(
	operatorServiceAccount, operatorNamespace, allowedServiceAccounts string,
	allowPrivilegedExtraContainers bool,
	allowedHostPathPrefixes, allowedClusterTriggerAuthentications string,
) (controller.SpecPolicy, error) {
	return newSpecPolicyFromToken(
		operatorServiceAccount,
		operatorNamespace,
		allowedServiceAccounts,
		allowPrivilegedExtraContainers,
		allowedHostPathPrefixes,
		allowedClusterTriggerAuthentications,
		inClusterTokenPath,
	)
}

func newSpecPolicyFromToken(
	operatorServiceAccount, operatorNamespace, allowedServiceAccounts string,
	allowPrivilegedExtraContainers bool,
	allowedHostPathPrefixes, allowedClusterTriggerAuthentications, tokenPath string,
) (controller.SpecPolicy, error) {
	operatorServiceAccount = strings.TrimSpace(operatorServiceAccount)
	operatorNamespace = strings.TrimSpace(operatorNamespace)
	if operatorServiceAccount == "" || operatorNamespace == "" {
		if namespace, name, ok := serviceAccountFromToken(tokenPath); ok {
			if operatorServiceAccount == "" {
				operatorServiceAccount = name
			}
			if operatorNamespace == "" && operatorServiceAccount == name {
				operatorNamespace = namespace
			}
		}
	}
	prefixes := splitList(allowedHostPathPrefixes)
	for _, prefix := range prefixes {
		if !pathpkg.IsAbs(prefix) {
			return controller.SpecPolicy{}, fmt.Errorf("--allowed-host-path-prefixes entry %q must be an absolute path", prefix)
		}
		if slices.Contains(strings.Split(prefix, "/"), "..") {
			return controller.SpecPolicy{}, fmt.Errorf("--allowed-host-path-prefixes entry %q must not contain '..'", prefix)
		}
	}
	return controller.SpecPolicy{
		OperatorServiceAccount:               operatorServiceAccount,
		OperatorNamespace:                    operatorNamespace,
		AllowedServiceAccounts:               splitList(allowedServiceAccounts),
		AllowPrivilegedExtraContainers:       allowPrivilegedExtraContainers,
		AllowedHostPathPrefixes:              prefixes,
		AllowedClusterTriggerAuthentications: splitList(allowedClusterTriggerAuthentications),
	}, nil
}

// serviceAccountFromToken reads the namespace and name of the ServiceAccount a
// projected token was issued to from its "sub" claim
// (system:serviceaccount:<namespace>:<name>). The token is the operator's own
// credential, so its signature is not checked here.
func serviceAccountFromToken(path string) (string, string, bool) {
	token, err := os.ReadFile(path)
	if err != nil {
		return "", "", false
	}
	parts := strings.Split(strings.TrimSpace(string(token)), ".")
	if len(parts) != 3 {
		return "", "", false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", "", false
	}
	var claims struct {
		Subject string `json:"sub"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return "", "", false
	}
	fields := strings.Split(claims.Subject, ":")
	if len(fields) != 4 || fields[0] != "system" || fields[1] != "serviceaccount" || fields[2] == "" || fields[3] == "" {
		return "", "", false
	}
	return fields[2], fields[3], true
}

func splitList(value string) []string {
	var items []string
	for item := range strings.SplitSeq(value, ",") {
		if item = strings.TrimSpace(item); item != "" {
			items = append(items, item)
		}
	}
	return items
}

// Only the operator administrator chooses the scheduler and credentials.
// Never dial an address supplied in an RbeWorker or its ConfigMaps.
func schedulerConnection(address, tlsDir string) (*grpc.ClientConn, error) {
	if address == "" && tlsDir == "" {
		return nil, nil
	}
	host, port, err := net.SplitHostPort(address)
	number, parseErr := strconv.ParseUint(port, 10, 16)
	if err != nil || host == "" || parseErr != nil || number == 0 {
		return nil, fmt.Errorf("--build-queue-state-address must be a host:port")
	}
	creds := insecure.NewCredentials()
	if tlsDir != "" {
		ca, err := os.ReadFile(filepath.Join(tlsDir, "ca.crt"))
		if err != nil {
			return nil, err
		}
		roots := x509.NewCertPool()
		if !roots.AppendCertsFromPEM(ca) {
			return nil, fmt.Errorf("no CA certificates in %s/ca.crt", tlsDir)
		}
		cert, err := tls.LoadX509KeyPair(filepath.Join(tlsDir, "tls.crt"), filepath.Join(tlsDir, "tls.key"))
		if err != nil {
			return nil, err
		}
		creds = credentials.NewTLS(&tls.Config{
			MinVersion: tls.VersionTLS12, RootCAs: roots, ServerName: host, Certificates: []tls.Certificate{cert},
		})
	}
	return grpc.NewClient(address, grpc.WithTransportCredentials(creds))
}
