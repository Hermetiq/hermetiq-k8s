package telemetry

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"testing"
	"time"

	collectormetrics "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"
)

type metricReceiver struct {
	collectormetrics.UnimplementedMetricsServiceServer
	requests chan *collectormetrics.ExportMetricsServiceRequest
}

func (r *metricReceiver) Export(_ context.Context, request *collectormetrics.ExportMetricsServiceRequest) (*collectormetrics.ExportMetricsServiceResponse, error) {
	select {
	case r.requests <- request:
	default:
	}
	return &collectormetrics.ExportMetricsServiceResponse{}, nil
}

func TestPoolMetricOTLPExport(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	receiver := &metricReceiver{requests: make(chan *collectormetrics.ExportMetricsServiceRequest, 1)}
	collectormetrics.RegisterMetricsServiceServer(server, receiver)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	provider, err := Setup(t.Context(), Options{MetricsEnabled: true, Endpoint: listener.Addr().String(), Insecure: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })
	provider.Recorder().RecordPoolConfig(PoolConfig{
		Namespace: "test-buildbarn", Name: "test-worker", UID: "test-uid",
		Platform: "{}", SizeClass: "0", MinReplicas: 1,
	})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if err := provider.meterProvider.ForceFlush(ctx); err != nil {
		t.Fatal(err)
	}
	var request *collectormetrics.ExportMetricsServiceRequest
	select {
	case request = <-receiver.requests:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if len(request.ResourceMetrics) != 1 || len(request.ResourceMetrics[0].ScopeMetrics) != 1 {
		t.Fatalf("unexpected OTLP resource/scope count: %v", request)
	}
	metrics := request.ResourceMetrics[0].ScopeMetrics[0].Metrics
	if len(metrics) != 1 || metrics[0].Name != "bb_worker_operator_pool_min_replicas" || metrics[0].Unit != "" {
		t.Fatalf("unexpected OTLP pool instrument: %v", metrics)
	}
	points := metrics[0].GetGauge().GetDataPoints()
	if len(points) != 1 || points[0].GetAsInt() != 1 || len(points[0].Attributes) != 6 {
		t.Fatalf("unexpected OTLP pool datapoint: %v", points)
	}
	// Optional end-to-end validation against an isolated VictoriaMetrics server.
	// The normal test still exercises the real SDK/exporter/OTLP gRPC boundary.
	if endpoint := os.Getenv("TEST_VICTORIAMETRICS_URL"); endpoint != "" {
		verifyPoolMetricInVictoriaMetrics(t, ctx, endpoint, request)
	}
}

func verifyPoolMetricInVictoriaMetrics(t *testing.T, ctx context.Context, endpoint string, request *collectormetrics.ExportMetricsServiceRequest) {
	t.Helper()
	payload, err := proto.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	post, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+"/opentelemetry/v1/metrics", bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	post.Header.Set("Content-Type", "application/x-protobuf")
	response, err := http.DefaultClient.Do(post)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, response.Body)
	_ = response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("OTLP ingestion status = %d", response.StatusCode)
	}
	pointTime := request.ResourceMetrics[0].ScopeMetrics[0].Metrics[0].GetGauge().DataPoints[0].TimeUnixNano
	query := url.Values{
		"query":   {`bb_worker_operator_pool_min_replicas{namespace="test-buildbarn",pool="test-worker",pool_uid="test-uid",platform="{}",size_class="0"}`},
		"time":    {strconv.FormatUint(pointTime/uint64(time.Second)+1, 10)},
		"nocache": {"1"},
	}
	get, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"/api/v1/query?"+query.Encode(), nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err = http.DefaultClient.Do(get)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	var result struct {
		Data struct {
			Result []struct {
				Value []any `json:"value"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if len(result.Data.Result) != 1 || len(result.Data.Result[0].Value) != 2 || result.Data.Result[0].Value[1] != "1" {
		t.Fatalf("VictoriaMetrics did not retain the instrument name and labels: %#v", result)
	}
}
