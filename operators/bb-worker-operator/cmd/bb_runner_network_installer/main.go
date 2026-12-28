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

// bb_runner_network_installer replaces the upstream installer's entrypoint: it
// installs the upstream bb_runner together with bb_runner_network.
package main

import (
	"context"
	"errors"
	"log"
	"os"

	"hermetiq.com/bb-worker/internal/runnerinstall"
)

const (
	defaultDestination = "/bb"
	upstreamInstaller  = "/app/bb_runner_installer"
	networkLauncher    = "/app/bb_runner_network"
)

type installFunc func(ctx context.Context, upstreamPath, launcherPath, destination string) error

func main() {
	if err := run(context.Background(), os.Args[1:], runnerinstall.Install); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, args []string, install installFunc) error {
	destination := defaultDestination
	switch len(args) {
	case 0:
	case 1:
		destination = args[0]
	default:
		return errors.New("usage: bb_runner_network_installer [installation_path]")
	}
	if err := install(ctx, upstreamInstaller, networkLauncher, destination); err != nil {
		return err
	}
	log.Printf("Installed bb_runner and bb_runner_network in %s", destination)
	return nil
}
