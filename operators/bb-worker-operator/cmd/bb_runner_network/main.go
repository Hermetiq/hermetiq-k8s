// bb_runner_network configures the action user's egress policy, then execs bb_runner.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"

	"hermetiq.com/bb-worker/internal/runnernetwork"
)

func parseArgs(args []string) (runnernetwork.Config, error) {
	flags := flag.NewFlagSet("bb_runner_network", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	uid := flags.Uint64("uid", 0, "non-root user ID used by build actions")
	if err := flags.Parse(args); err != nil {
		return runnernetwork.Config{}, err
	}
	if *uid >= math.MaxUint32 {
		return runnernetwork.Config{}, errors.New("action UID exceeds supported range")
	}
	config := runnernetwork.Config{UID: uint32(*uid), Command: flags.Args()}
	return config, config.Validate()
}

func main() {
	config, err := parseArgs(os.Args[1:])
	if errors.Is(err, flag.ErrHelp) {
		_, _ = fmt.Fprintln(os.Stdout, "usage: bb_runner_network --uid UID -- /absolute/runner [args...]")
		return
	}
	if err == nil {
		err = runnernetwork.Launch(config)
	}
	_, _ = fmt.Fprintln(os.Stderr, "bb_runner_network:", err)
	os.Exit(1)
}
