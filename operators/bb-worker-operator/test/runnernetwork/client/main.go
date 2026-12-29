// Command client exercises the real runner RPC from an isolated test network.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	runner "github.com/buildbarn/bb-remote-execution/pkg/proto/runner"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
)

func run() error {
	if len(os.Args) != 4 {
		return fmt.Errorf("usage: client address request.json timeout")
	}
	data, err := os.ReadFile(os.Args[2])
	if err != nil {
		return err
	}
	var request runner.RunRequest
	if err := protojson.Unmarshal(data, &request); err != nil {
		return err
	}
	timeout, err := time.ParseDuration(os.Args[3])
	if err != nil {
		return err
	}
	connection, err := grpc.NewClient(os.Args[1], grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return err
	}
	defer func() { _ = connection.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	started := time.Now()
	response, rpcErr := runner.NewRunnerClient(connection).Run(ctx, &request)
	result := map[string]any{"code": status.Code(rpcErr).String(), "elapsedSeconds": time.Since(started).Seconds()}
	if rpcErr != nil {
		result["error"] = rpcErr.Error()
	} else {
		result["exitCode"] = response.ExitCode
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}

func main() {
	if err := run(); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
