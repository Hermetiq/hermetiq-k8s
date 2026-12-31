package main

import (
	"regexp"
	"slices"
	"strings"
)

// command is a Buck2 command line, taken apart.
type command struct {
	args       []string
	subcommand string // empty if it isn't one that builds
	at         int    // index of subcommand in args
	flags      []string
	targets    []string
	// chdirAt and chdirEnd enclose the --chdir flag in args.
	chdirAt, chdirEnd int
	// config holds the flags that change the configuration or the daemon, for
	// asking Buck2 about the configuration this build will have.
	config []string
}

var buildSubcommands = []string{"build", "test", "run", "install", "bxl"}

// valueFlags are Buck2's flags that take their value from the next argument.
// A flag missing here only makes its value look like a target in Hermetiq.
var valueFlags = []string{
	"-M", "--materializations", "--upload-final-artifacts", "--out", "--build-report",
	"--enable-optional-validations", "--build-report-options", "--streaming-build-report",
	"-j", "--num-threads", "-u", "--target-universe", "--target-platforms", "-m", "--modifier",
	"--overall-timeout", "-c", "--config", "--config-file", "--fake-host", "--fake-arch",
	"--fake-xcode-version", "--preemptible", "--exit-when", "--profile-patterns",
	"--profile-patterns-output", "--profile-patterns-mode", "--console", "--ui", "--event-log",
	"--write-build-id", "--unstable-write-invocation-record", "--command-report-path",
	"--isolation-dir", "-v", "--verbose", "--oncall", "--client-metadata", "--setting", "--agent-context",
	"--flagfile", "--chdir", "--command-args-file", "--user-event-log", "--activity", "--intent-uri",
	"-a", "-i", "-s", "--serial", "--include", "--exclude", "--exclude-targets",
	"--test-executor-stdout", "--test-executor-stderr", "--write-test-id",
}

var configFlags = []string{
	"-c", "--config", "--config-file", "-m", "--modifier", "--isolation-dir", "--setting",
	"--fake-host", "--fake-arch", "--fake-xcode-version",
}

func parseCommand(args []string) command {
	c := command{args: args}
	for i := 1; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			return c // The rest is for the program that Buck2 runs.
		case !strings.HasPrefix(a, "-"):
			if c.subcommand == "run" && len(c.targets) == 1 {
				return c // So is this, without a "--".
			}
			if c.subcommand == "" && slices.Contains(buildSubcommands, a) {
				c.subcommand, c.at = a, i
			} else if c.subcommand != "" {
				c.targets = append(c.targets, a)
			}
		default:
			at := i
			name, value, joined := strings.Cut(a, "=")
			if !joined && slices.Contains(valueFlags, name) && i+1 < len(args) {
				i++
				value, joined = args[i], true
			}
			if slices.Contains(configFlags, name) {
				c.config = append(c.config, name, value)
			}
			if name == "--chdir" {
				c.chdirAt, c.chdirEnd = at, i+1
			}
			if joined {
				name += "=" + value
			}
			c.flags = append(c.flags, name)
		}
	}
	return c
}

// flag is the last value of a flag, or "".
func (c *command) flag(name string) string {
	for _, f := range slices.Backward(c.flags) {
		if v, ok := strings.CutPrefix(f, name+"="); ok {
			return v
		}
	}
	return ""
}

// has reports whether a flag without a value was given.
func (c *command) has(name string) bool { return slices.Contains(c.flags, name) }

// insert adds flags right after the subcommand. Later arguments can belong to
// the program that buck2 run starts.
func (c *command) insert(flags ...string) []string {
	return slices.Insert(slices.Clone(c.args), c.at+1, flags...)
}

// secretConfig matches a config value that can hold a credential, as in
// -c buck2_re_client.http_headers=Authorization:...
var secretConfig = regexp.MustCompile(`(?is)^((?:-c=?|--config=)?[\w#/-]+\.[\w-]*(?:header|token|secret|passw|credential|api_?key|private_?key)[\w-]*=).+`)

// redact removes credentials from arguments before they are reported.
func redact(args []string) []string {
	out := make([]string, 0, len(args))
	for _, a := range args {
		out = append(out, secretConfig.ReplaceAllString(a, "${1}REDACTED"))
	}
	return out
}
