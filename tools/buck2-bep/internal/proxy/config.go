// Package proxy is a local gRPC proxy for Buck2's remote execution traffic.
//
// Buck2 can't run a credential helper, and reads its http_headers only when
// its daemon starts, so a token in them expires while the daemon runs. The
// proxy sits on localhost between Buck2 and Buildbarn. It forwards every call
// unchanged, and adds a fresh token from the credential helper to each one.
//
// Buck2 and the proxy check each other with certificates from a CA that only
// this proxy uses: Buck2 refuses a process that took the proxy's port, and the
// proxy refuses callers without Buck2's client certificate.
package proxy

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// Files in the proxy's directory.
const (
	ConfigFile    = "config.json"
	CACertFile    = "ca.pem"     // Buck2's tls_ca_certs
	CAKeyFile     = "ca-key.pem" // only for issuing the two certificates
	ServerFile    = "server.pem" // the proxy's certificate and key
	ClientFile    = "client.pem" // Buck2's tls_client_cert: certificate and key
	DefaultListen = "127.0.0.1:8981"
)

// DefaultConnections is how many HTTP/2 connections the proxy keeps to
// Buildbarn. One connection can be reset under load (bb_clientd's lesson);
// Siso opens 25 each for CAS and execution.
const DefaultConnections = 16

// DefaultMaxMessageBytes is the largest gRPC message the proxy passes on.
// gRPC's own default of 4 MiB is too small for batch CAS calls.
const DefaultMaxMessageBytes = 64 << 20

// Config is the proxy's config.json.
type Config struct {
	// Listen is a loopback host:port.
	Listen string `json:"listen"`
	// Upstream is Buildbarn's address, as grpcs://host:port.
	Upstream string `json:"upstream"`
	// CredentialHelper is the absolute path of a Bazel credential helper.
	CredentialHelper string `json:"credential_helper"`
	// UpstreamCA, if set, is a PEM file the upstream certificate must chain
	// to, instead of the system roots.
	UpstreamCA string `json:"upstream_ca,omitempty"`
	// Connections to the upstream.
	Connections int `json:"connections,omitempty"`
	// MaxMessageBytes is the largest message passed in either direction.
	MaxMessageBytes int `json:"max_message_bytes,omitempty"`
}

// DefaultDir is where the proxy keeps its files unless told otherwise.
func DefaultDir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "buck2-bep", "proxy"), nil
}

// Validate checks c and fills in defaults.
func (c *Config) Validate() error {
	if c.Listen == "" {
		c.Listen = DefaultListen
	}
	if c.Connections <= 0 {
		c.Connections = DefaultConnections
	}
	if c.MaxMessageBytes <= 0 {
		c.MaxMessageBytes = DefaultMaxMessageBytes
	}
	if err := checkLoopback(c.Listen); err != nil {
		return err
	}
	if _, err := c.UpstreamHost(); err != nil {
		return err
	}
	if c.CredentialHelper == "" {
		return errors.New("no credential helper: the proxy exists to add its headers")
	}
	if !filepath.IsAbs(c.CredentialHelper) {
		return fmt.Errorf("credential helper %q: give an absolute path", c.CredentialHelper)
	}
	return nil
}

// UpstreamHost is the host:port of Upstream. Only grpcs:// is accepted: the
// proxy adds credentials, and never sends them in plaintext.
func (c *Config) UpstreamHost() (string, error) {
	u, err := url.Parse(c.Upstream)
	if err != nil || u.Scheme != "grpcs" || u.Host == "" || (u.Path != "" && u.Path != "/") || u.User != nil || u.RawQuery != "" {
		return "", fmt.Errorf("upstream %q: give it as grpcs://host:port", c.Upstream)
	}
	host := u.Host
	if u.Port() == "" {
		host = net.JoinHostPort(u.Hostname(), "443")
	}
	return host, nil
}

// checkLoopback refuses any listen address that other machines could reach.
func checkLoopback(listen string) error {
	host, _, err := net.SplitHostPort(listen)
	if err != nil {
		return fmt.Errorf("listen address %q: %w", listen, err)
	}
	if strings.EqualFold(host, "localhost") {
		return fmt.Errorf("listen address %q: give 127.0.0.1 or [::1], not localhost", listen)
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("listen address %q: the proxy listens on loopback only", listen)
	}
	return nil
}

// LoadConfig reads dir's config.json, after checking that only the user can
// change it.
func LoadConfig(dir string) (*Config, error) {
	if err := checkPrivateDir(dir); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, ConfigFile)
	if err := checkNotWritableByOthers(path); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path) //nolint:gosec // G304: the user's own config
	if err != nil {
		return nil, err
	}
	var c Config
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if err := c.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &c, nil
}

// ReadUpstream returns the upstream of the proxy whose files are in dir,
// without the permission checks that running it needs. buck2-bep uses it to
// report the real Buildbarn address for a build that goes through the proxy.
func ReadUpstream(dir string) (string, error) {
	data, err := os.ReadFile(filepath.Join(dir, ConfigFile)) //nolint:gosec // G304: the user's own config
	if err != nil {
		return "", err
	}
	var c Config
	if err := json.Unmarshal(data, &c); err != nil {
		return "", err
	}
	return c.UpstreamHost()
}

func writeConfig(dir string, c *Config) error {
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return writePrivate(filepath.Join(dir, ConfigFile), append(data, '\n'))
}
