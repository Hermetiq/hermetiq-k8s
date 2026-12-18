// Command siso-bep runs a Siso build and reports it to a Build Event Service
// as Bazel Build Event Protocol, so the build shows up in Hermetiq.
//
//	siso-bep --bes_backend=grpc://localhost:50091 --project=<id> -- \
//	    autoninja -C out/Default chrome
//
// Siso talks REAPI directly and sends no BEP. The wrapper passes Siso a
// -build_id equal to the BEP invocation ID, so the REAPI tool_invocation_id on
// every remote action (seen by BB CAL and the cache proxy) matches the
// invocation. It reports the console output while the build runs, reads
// Siso's -frontend_file stream for failed steps, and after the build turns
// siso_metrics.json into targets, actions and build metrics.
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"

	"github.com/Hermetiq/hermetiq-k8s/tools/siso-bep/internal/bep"
)

type options struct {
	bep.Options
	noFrontend bool
}

func parseOptions(args []string) (*options, error) {
	fs := flag.NewFlagSet("siso-bep", flag.ContinueOnError)
	o := &options{Options: bep.Options{CredentialHelper: os.Getenv("SISO_CREDENTIAL_HELPER")}}
	o.Register(fs)
	fs.BoolVar(&o.noFrontend, "no_frontend", false, "Don't pass -frontend_file to Siso. Failed steps' output then comes only from siso_output.")
	if err := o.Parse(fs, args, "<siso ninja | autoninja> [build args]"); err != nil {
		return nil, err
	}
	return o, nil
}

func main() {
	log.SetFlags(0)
	log.SetPrefix("")
	opts, err := parseOptions(os.Args[1:])
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		log.Print(err)
		os.Exit(2)
	}
	os.Exit(run(opts))
}

func run(opts *options) int {
	ctx := context.Background()
	args, ids := prepareSisoArgs(opts.Command)
	b := &sisoBuild{id: ids.invocationID, outDir: sisoOutDir(args), command: opts.Command, started: time.Now(), noFrontend: opts.noFrontend}
	inv := &bep.Invocation{ID: ids.invocationID, BuildID: ids.jobID, Started: b.started, Tool: "siso", Subcommand: "ninja", Kind: "build", Command: opts.Command}
	inv.CollectEnvironment(ctx, b.workspaceDir(), opts.Metadata)
	return bep.Run(ctx, &opts.Options, b, inv, args, nil)
}

// unblockFIFO opens and closes the write end, so a reader still waiting to
// open the FIFO (Siso never opened it, say because it failed early) returns.
func unblockFIFO(path string) {
	f, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0) //nolint:gosec // G304: our own FIFO
	if err == nil {
		_ = f.Close()
	}
}

// waitFrontend waits for the frontend reader goroutine to finish, retrying
// unblockFIFO in case the build exited before the reader entered open(2).
func waitFrontend(path string, done <-chan struct{}) {
	unblockFIFO(path)
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case <-done:
			return
		case <-tick.C:
			unblockFIFO(path)
		case <-deadline:
			log.Printf("frontend stream did not close")
			return
		}
	}
}

type sisoIDs struct {
	invocationID string
	jobID        string
}

// prepareSisoArgs reuses -build_id and -job_id when the caller passed them,
// and otherwise adds them. Siso sends -build_id as the REAPI
// tool_invocation_id and -job_id as correlated_invocations_id.
func prepareSisoArgs(command []string) ([]string, sisoIDs) {
	args := append([]string(nil), command...)
	ids := sisoIDs{
		invocationID: flagValue(args, "build_id"),
		jobID:        flagValue(args, "job_id"),
	}
	if ids.invocationID == "" {
		ids.invocationID = uuid.NewString()
		args = insertSisoFlags(args, "--build_id="+ids.invocationID)
	}
	if ids.jobID == "" {
		ids.jobID = uuid.NewString()
		args = insertSisoFlags(args, "--job_id="+ids.jobID)
	}
	return args, ids
}

// insertSisoFlags puts flags where Siso parses them: right after the "ninja"
// subcommand, or after argv[0] for wrappers such as autoninja. Go's flag
// package stops at the first target, so appending them would turn them into
// targets. Callers pass flags with two dashes: autoninja treats any argument
// starting with -j as its jobs flag and -t as a tool, so it would rewrite
// -job_id=X into --remote_jobs=ob_id=X and Siso would reject it.
func insertSisoFlags(args []string, flags ...string) []string {
	if len(args) == 0 {
		return append([]string(nil), flags...)
	}
	at := 1
	if !strings.Contains(filepath.Base(args[0]), "autoninja") {
		// The subcommand can follow Siso's own flags and their values
		// (siso -log_dir /tmp ninja ...), so look for it up to -C or --.
		for i := 1; i < len(args); i++ {
			a := args[i]
			if a == "ninja" {
				at = i + 1
				break
			}
			if a == "--" || strings.HasPrefix(a, "-C") || strings.HasPrefix(a, "--C") {
				break
			}
		}
	}
	out := make([]string, 0, len(args)+len(flags))
	out = append(out, args[:at]...)
	out = append(out, flags...)
	return append(out, args[at:]...)
}

// flagValue finds -name=value, --name=value, -name value or --name value.
// For single-letter flags such as -C it also matches -Cvalue. When a flag
// appears more than once, the last value wins.
func flagValue(args []string, name string) string {
	var val string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			break
		}
		trimmed := strings.TrimLeft(a, "-")
		if trimmed == a || len(a)-len(trimmed) > 2 {
			continue
		}
		if v, ok := strings.CutPrefix(trimmed, name+"="); ok {
			val = v
			continue
		}
		if trimmed == name && i+1 < len(args) {
			val = args[i+1]
			i++
			continue
		}
		if len(name) == 1 && len(a) > 2 && strings.HasPrefix(a, "-"+name) {
			val = a[2:]
		}
	}
	return val
}

func sisoOutDir(args []string) string {
	if dir := flagValue(args, "C"); dir != "" {
		return dir
	}
	return "."
}
