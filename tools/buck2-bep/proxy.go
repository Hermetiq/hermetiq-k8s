package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"text/template"

	"github.com/Hermetiq/hermetiq-k8s/tools/buck2-bep/internal/proxy"
)

const proxyUsage = `usage: buck2-bep proxy <command> [flags]

Buck2 reads the token in http_headers only when its daemon starts. The proxy
runs on this machine between Buck2 and Buildbarn, and adds a fresh token from
the credential helper to every call, so builds and daemons can outlive a token.

Commands:
  init     create the proxy's certificates and configuration, and print the
           [buck2_re_client] lines for Buck2. Run it again to renew the
           certificates or change the configuration.
  run      run the proxy
  service  write a systemd user unit (Linux) or launchd agent (macOS) that
           keeps the proxy running

Run "buck2-bep proxy <command> -h" for its flags.
`

func proxyMain(args []string) int {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, proxyUsage)
		return 2
	}
	var err error
	switch args[0] {
	case "init":
		err = proxyInit(args[1:])
	case "run":
		err = proxyRun(args[1:])
	case "service":
		err = proxyService(args[1:])
	case "-h", "-help", "--help", "help":
		fmt.Print(proxyUsage)
		return 0
	default:
		fmt.Fprint(os.Stderr, proxyUsage)
		return 2
	}
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		log.Print(err)
		return 1
	}
	return 0
}

func dirFlag(fs *flag.FlagSet) *string {
	def, _ := proxy.DefaultDir()
	return fs.String("dir", def, "the proxy's directory, for its configuration and certificates. Use one per Buildbarn address and project.")
}

func proxyInit(args []string) error {
	fs := flag.NewFlagSet("buck2-bep proxy init", flag.ContinueOnError)
	dir := dirFlag(fs)
	cfg := &proxy.Config{}
	fs.StringVar(&cfg.Upstream, "upstream", "", "Buildbarn's address, as grpcs://host:port (required)")
	fs.StringVar(&cfg.CredentialHelper, "credential_helper", "", "Bazel-style credential helper for Buildbarn (required)")
	fs.StringVar(&cfg.Listen, "listen", proxy.DefaultListen, "loopback address to listen on")
	fs.StringVar(&cfg.UpstreamCA, "upstream_ca", "", "PEM file of the CA Buildbarn's certificate chains to, instead of the system roots")
	fs.IntVar(&cfg.Connections, "connections", proxy.DefaultConnections, "HTTP/2 connections to Buildbarn")
	instance := fs.String("instance_name", "<project ID>", "instance name to print in the Buck2 configuration")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	for _, p := range []*string{&cfg.CredentialHelper, &cfg.UpstreamCA, dir} {
		if *p != "" {
			abs, err := filepath.Abs(*p)
			if err != nil {
				return err
			}
			*p = abs
		}
	}
	if err := proxy.Init(*dir, cfg); err != nil {
		return err
	}
	fmt.Printf(`Wrote the proxy's configuration and certificates to %s.

Add this to .buckconfig or .buckconfig.local, without any http_headers:

[buck2_re_client]
address = %s
tls = true
tls_ca_certs = %s
tls_client_cert = %s
instance_name = %s

Then start the proxy with "buck2-bep proxy service" (to keep it running) or
"buck2-bep proxy run --dir=%s", and restart Buck2's daemon with "buck2 kill".
`, *dir, cfg.Listen, homeRelative(filepath.Join(*dir, proxy.CACertFile)), homeRelative(filepath.Join(*dir, proxy.ClientFile)), *instance, *dir)
	return nil
}

// homeRelative writes a path under the home directory with $HOME, which
// Buck2 expands, so the configuration works for everyone who runs init.
func homeRelative(path string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	if rel, err := filepath.Rel(home, path); err == nil && !strings.HasPrefix(rel, "..") {
		return "$HOME/" + filepath.ToSlash(rel)
	}
	return path
}

func proxyRun(args []string) error {
	fs := flag.NewFlagSet("buck2-bep proxy run", flag.ContinueOnError)
	dir := dirFlag(fs)
	logPath := fs.String("log", "", "append log lines to this file instead of stderr")
	if err := fs.Parse(args); err != nil {
		return err
	}
	out := io.Writer(os.Stderr)
	if *logPath != "" {
		f, err := os.OpenFile(*logPath, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600) //nolint:gosec // G304: the user's own log file
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		out = f
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	logger := log.New(out, "buck2-bep proxy: ", 0)
	return proxy.Run(ctx, *dir, logger)
}

// The service manager holds the proxy's port and starts the proxy when Buck2
// first connects, so it doesn't run until a build needs it.
var systemdSocket = template.Must(template.New("socket").Parse(`[Unit]
Description=buck2-bep proxy socket: starts the proxy when Buck2 first connects

[Socket]
ListenStream={{.Listen}}
NoDelay=true

[Install]
WantedBy=sockets.target
`))

var systemdService = template.Must(template.New("service").Parse(`[Unit]
Description=buck2-bep proxy: adds Hermetiq credentials to Buck2's remote execution calls
Requires={{.Name}}.socket

[Service]
ExecStart="{{.Exe}}" proxy run "--dir={{.Dir}}"
Restart=on-failure
RestartSec=2
`))

var launchdAgent = template.Must(template.New("plist").Parse(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>dev.hermetiq.{{.Name}}</string>
  <key>ProgramArguments</key>
  <array>
    <string>{{.Exe}}</string><string>proxy</string><string>run</string><string>--dir={{.Dir}}</string><string>--log={{.Log}}</string>
  </array>
  <key>Sockets</key>
  <dict>
    <key>Listeners</key>
    <dict>
      <key>SockNodeName</key><string>{{.Host}}</string>
      <key>SockServiceName</key><string>{{.Port}}</string>
      <key>SockType</key><string>stream</string>
    </dict>
  </dict>
  <key>inetdCompatibility</key>
  <dict><key>Wait</key><true/></dict>
</dict>
</plist>
`))

func proxyService(args []string) error {
	fs := flag.NewFlagSet("buck2-bep proxy service", flag.ContinueOnError)
	dir := dirFlag(fs)
	name := fs.String("name", "buck2-bep-proxy", "service name; use one per proxy directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := proxy.LoadConfig(*dir)
	if err != nil {
		return fmt.Errorf("run \"buck2-bep proxy init\" first: %w", err)
	}
	host, port, err := net.SplitHostPort(cfg.Listen)
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return err
	}
	if strings.ContainsAny(exe+*dir, "\"\\\n%$<>&") || strings.ContainsAny(*name, "/\\ \"\n") {
		return errors.New("the binary's path, the directory or the name has a character a service file can't hold")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	data := serviceData{Exe: exe, Dir: *dir, Name: *name, Log: filepath.Join(*dir, "proxy.log"), Listen: cfg.Listen, Host: host, Port: port}
	files, next, err := serviceFiles(runtime.GOOS, home, data)
	if err != nil {
		return err
	}
	var wrote []string
	for path, tmpl := range files {
		if err := writeService(path, tmpl, data); err != nil {
			return err
		}
		wrote = append(wrote, path)
	}
	slices.Sort(wrote)
	_, _ = io.WriteString(os.Stdout, "Wrote "+strings.Join(wrote, " and ")+".\nThe proxy starts when Buck2 first connects. Turn that on with:\n\n"+next+"\n")
	return nil
}

type serviceData struct{ Exe, Dir, Name, Log, Listen, Host, Port string }

// serviceFiles returns the files to write for goos and the command that turns
// them on.
func serviceFiles(goos, home string, data serviceData) (map[string]*template.Template, string, error) {
	switch goos {
	case "linux":
		units := filepath.Join(home, ".config", "systemd", "user")
		return map[string]*template.Template{
			filepath.Join(units, data.Name+".socket"):  systemdSocket,
			filepath.Join(units, data.Name+".service"): systemdService,
		}, "systemctl --user daemon-reload && systemctl --user enable --now " + data.Name + ".socket\njournalctl --user -u " + data.Name, nil
	case "darwin":
		path := filepath.Join(home, "Library", "LaunchAgents", "dev.hermetiq."+data.Name+".plist")
		return map[string]*template.Template{path: launchdAgent}, "launchctl bootstrap gui/$(id -u) " + path, nil
	default:
		return nil, "", fmt.Errorf("no service manager support on %s: run \"buck2-bep proxy run\" yourself", goos)
	}
}

func writeService(path string, tmpl *template.Template, data serviceData) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600) //nolint:gosec // G304: the user's service directory
	if err != nil {
		return err
	}
	if err := tmpl.Execute(f, data); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}
