package bep

import (
	"errors"
	"flag"
	"fmt"
	"strings"
	"time"
)

type stringList []string

func (s *stringList) String() string     { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error { *s = append(*s, v); return nil }

// Options are the flags every wrapper has.
type Options struct {
	BESBackend       string
	Headers          []string
	Metadata         []string
	ProjectID        string
	User             string
	CredentialHelper string
	ResultsURL       string
	AllActions       bool
	NoProfile        bool
	FlushTimeout     time.Duration
	Command          []string
}

// Register adds the flags to fs. CredentialHelper's current value is its default.
func (o *Options) Register(fs *flag.FlagSet) {
	fs.StringVar(&o.BESBackend, "bes_backend", "", "Build Event Service address: grpc://host:port (plaintext) or grpcs://host:port (TLS). Empty runs the build without reporting.")
	fs.Var((*stringList)(&o.Headers), "bes_header", "Extra BES request header as NAME=VALUE. Repeatable.")
	fs.Var((*stringList)(&o.Metadata), "metadata", "Build metadata as KEY=VALUE, like Bazel's --build_metadata. Repeatable.")
	fs.StringVar(&o.ProjectID, "project", "", "Hermetiq project ID. The build tool's REAPI instance name must be the same ID.")
	fs.StringVar(&o.User, "user", "", "Sent as x-forwarded-user, for BES endpoints that trust a forwarded identity (local labs).")
	fs.StringVar(&o.CredentialHelper, "credential_helper", o.CredentialHelper, "Bazel-style credential helper for BES request headers and the profile upload.")
	fs.StringVar(&o.ResultsURL, "results_url", "", "If set, printed with the invocation ID appended.")
	fs.BoolVar(&o.AllActions, "all_actions", false, "Report every step as an action, not just failed ones. Hermetiq stores successful actions only for projects that enable it.")
	fs.BoolVar(&o.NoProfile, "no_profile", false, "Don't upload a Bazel-format trace profile to the CAS. Hermetiq's timeline and insights need it.")
	fs.DurationVar(&o.FlushTimeout, "flush_timeout", 60*time.Second, "How long to wait for BES after the build finishes.")
}

// Parse parses args, which end in the build command. usage is the command's
// part of the usage line.
func (o *Options) Parse(fs *flag.FlagSet, args []string, usage string) error {
	fs.Usage = func() {
		_, _ = fmt.Fprintf(fs.Output(), "usage: %s [flags] -- %s\n\n", fs.Name(), usage)
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	o.Command = fs.Args()
	if len(o.Command) == 0 {
		fs.Usage()
		return errors.New("no build command given")
	}
	return nil
}
