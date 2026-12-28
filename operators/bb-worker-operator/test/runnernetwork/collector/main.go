// Command collector supplies local echo endpoints and records real runner spans.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"

	trace "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/grpc"
)

type collector struct {
	trace.UnimplementedTraceServiceServer
}

func (collector) Export(
	_ context.Context, request *trace.ExportTraceServiceRequest,
) (*trace.ExportTraceServiceResponse, error) {
	for _, resource := range request.ResourceSpans {
		for _, scope := range resource.ScopeSpans {
			for _, span := range scope.Spans {
				if err := json.NewEncoder(os.Stdout).Encode(map[string]any{
					"span": span.Name, "attributes": resource.GetResource().GetAttributes(),
				}); err != nil {
					return nil, err
				}
			}
		}
	}
	return &trace.ExportTraceServiceResponse{}, nil
}

func echoTCP(listener net.Listener) {
	for {
		connection, err := listener.Accept()
		if err != nil {
			return
		}
		go func() {
			defer func() { _ = connection.Close() }()
			_, _ = io.Copy(connection, connection)
		}()
	}
}

func echoUDP(connection net.PacketConn) {
	buffer := make([]byte, 1024)
	for {
		n, peer, err := connection.ReadFrom(buffer)
		if err != nil {
			return
		}
		if _, err := connection.WriteTo(buffer[:n], peer); err != nil {
			return
		}
	}
}

func run() error {
	tcp, err := net.Listen("tcp", ":8080")
	if err != nil {
		return err
	}
	defer func() { _ = tcp.Close() }()
	udp, err := net.ListenPacket("udp", ":8081")
	if err != nil {
		return err
	}
	defer func() { _ = udp.Close() }()
	listener, err := net.Listen("tcp", ":4317")
	if err != nil {
		return err
	}
	defer func() { _ = listener.Close() }()
	go echoTCP(tcp)
	go echoUDP(udp)
	server := grpc.NewServer()
	trace.RegisterTraceServiceServer(server, collector{})
	_, _ = fmt.Fprintln(os.Stdout, "collector-ready")
	return server.Serve(listener)
}

func main() {
	if err := run(); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
