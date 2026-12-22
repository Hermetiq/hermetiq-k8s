// Command buck2-bep runs a Buck2 build and reports it to a Build Event Service
// as Bazel Build Event Protocol, so the build shows up in Hermetiq.
//
//	buck2-bep --bes_backend=grpc://localhost:50091 --project=<id> -- \
//	    buck2 build //...
//
// Buck2 talks REAPI directly and sends no BEP. The wrapper sets
// BUCK_WRAPPER_UUID to the BEP invocation ID. Buck2 sends that ID as the REAPI
// tool_invocation_id of every remote action, so the actions that Buildbarn
// reports match the invocation. The wrapper reports the console output while
// the build runs. After the build it turns Buck2's event log and build report
// into targets, actions, build metrics and a profile.
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Hermetiq/hermetiq-k8s/tools/buck2-bep/internal/bep"
)

// invocationIDEnv is how Buck2 lets a wrapper choose the ID of a build.
const invocationIDEnv = "BUCK_WRAPPER_UUID"

func main() {
	log.SetFlags(0)
	log.SetPrefix("buck2-bep: ")
	if len(os.Args) > 1 && os.Args[1] == "proxy" {
		os.Exit(proxyMain(os.Args[2:]))
	}
	opts := &bep.Options{}
	fs := flag.NewFlagSet("buck2-bep", flag.ContinueOnError)
	opts.Register(fs)
	if err := opts.Parse(fs, os.Args[1:], "buck2 <build | test | run | install | bxl> [args]"); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		log.Print(err)
		os.Exit(2)
	}
	os.Exit(run(opts))
}

// added returns the names of the variables in env that the wrapper's own
// environment doesn't have.
func added(env []string) []string {
	var names []string
	for _, e := range env {
		name, _, _ := strings.Cut(e, "=")
		if _, ok := os.LookupEnv(name); !ok {
			names = append(names, name)
		}
	}
	return names
}

func run(opts *bep.Options) int {
	ctx := context.Background()
	// Another wrapper, such as a CI script, may have chosen the ID already.
	id := os.Getenv(invocationIDEnv)
	if _, err := uuid.Parse(id); err != nil {
		id = uuid.NewString()
	}
	cmd := parseCommand(opts.Command)
	buildCmd, prog, err := deferProgram(cmd)
	if err != nil {
		log.Print(err)
		return 1
	}
	inv := &bep.Invocation{
		ID:         id,
		BuildID:    uuid.NewString(),
		Started:    time.Now(),
		Tool:       "buck2",
		Subcommand: cmd.subcommand,
		Command:    redact(opts.Command),
		Flags:      redact(cmd.flags),
		Targets:    cmd.targets,
	}
	b := &buck2Build{id: id, cmd: buildCmd, daemons: defaultDaemonRecords()}
	var login []string
	if opts.BESBackend != "" || opts.CredentialHelper != "" {
		cwd, _ := os.Getwd()
		inv.CollectEnvironment(ctx, projectRoot(cwd), opts.Metadata)
		b.query(ctx, inv)
		if p := opts.ProjectID; p != "" && b.remote.instance != p && inv.RemoteExecutor != "" {
			log.Printf("[buck2_re_client] instance_name is %q, not the project ID %q. Hermetiq can't match this build's remote actions to it.", b.remote.instance, p)
		}
		login = b.login(ctx, opts.CredentialHelper)
	}
	env := append([]string{invocationIDEnv + "=" + id}, login...)
	exitCode := bep.Run(ctx, opts, b, inv, buildCmd.args, env)
	if prog != nil {
		prog.unset = added(login)
		return prog.finish(id, exitCode)
	}
	return exitCode
}
