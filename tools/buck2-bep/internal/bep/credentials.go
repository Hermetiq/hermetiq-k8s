package bep

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"google.golang.org/grpc/credentials"
)

// HelperCacheDuration is how long headers are reused when neither the helper
// nor a JWT in them says when they expire, matching Bazel's
// --credential_helper_cache_duration default.
const HelperCacheDuration = 30 * time.Minute

// helperRefreshSlack renews headers this long before they expire, so a call
// that starts just before expiry doesn't arrive with a stale token.
const helperRefreshSlack = 30 * time.Second

// helperRetryMin and helperRetryMax bound how long calls wait after the
// helper fails before it runs again, so a broken helper isn't run for every
// call.
const (
	helperRetryMin = time.Second
	helperRetryMax = time.Minute
)

// helperCredentials adds a Bazel credential helper's headers to every call.
// It reruns the helper when the headers expire, so a build that outlasts one
// token can still report its end. RequireTransportSecurity keeps the headers
// off plaintext connections.
//
// One call at a time runs the helper; the others wait for its result. After
// a failure, calls fail without running it again until a back-off passes.
type helperCredentials struct {
	helper string
	uri    string
	stderr io.Writer
	now    func() time.Time

	mu       sync.Mutex
	headers  map[string]string
	expires  time.Time
	err      error
	retryAt  time.Time
	failures int
}

func newHelperCredentials(helper, besBackend string) *helperCredentials {
	return &helperCredentials{helper: helper, uri: helperURI(besBackend), stderr: os.Stderr, now: time.Now}
}

// NewHelperCredentials returns per-call credentials from helper for uri. The
// helper's stderr goes to stderr; nil discards it.
func NewHelperCredentials(helper, uri string, stderr io.Writer) credentials.PerRPCCredentials {
	if stderr == nil {
		stderr = io.Discard
	}
	return &helperCredentials{helper: helper, uri: uri, stderr: stderr, now: time.Now}
}

// helperURI is the URI a credential helper is asked about: https:// for TLS
// endpoints, including ones given without a scheme.
func helperURI(besBackend string) string {
	switch {
	case strings.HasPrefix(besBackend, "grpcs://"):
		return "https://" + strings.TrimPrefix(besBackend, "grpcs://")
	case strings.HasPrefix(besBackend, "grpc://"):
		return "http://" + strings.TrimPrefix(besBackend, "grpc://")
	default:
		return "https://" + besBackend
	}
}

func (c *helperCredentials) GetRequestMetadata(ctx context.Context, _ ...string) (map[string]string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if c.headers != nil && now.Before(c.expires.Add(-helperRefreshSlack)) {
		return c.headers, nil
	}
	if c.err != nil && now.Before(c.retryAt) {
		return nil, c.err
	}
	headers, expires, err := runCredentialHelper(ctx, c.helper, c.uri, c.stderr)
	if err != nil {
		backoff := min(helperRetryMin<<min(c.failures, 6), helperRetryMax)
		c.failures++
		c.err, c.retryAt = err, c.now().Add(backoff)
		// Headers that haven't expired yet are still worth sending.
		if c.headers != nil && c.now().Before(c.expires) {
			return c.headers, nil
		}
		return nil, err
	}
	c.err, c.failures = nil, 0
	md := make(map[string]string, len(headers))
	for k, v := range headers {
		if len(v) > 0 {
			md[strings.ToLower(k)] = strings.Join(v, ",")
		}
	}
	if expires.IsZero() {
		expires = HeadersExpiry(headers)
	}
	if expires.IsZero() {
		expires = c.now().Add(HelperCacheDuration)
	}
	c.headers, c.expires = md, expires
	return md, nil
}

func (c *helperCredentials) RequireTransportSecurity() bool { return true }

// RunCredentialHelper runs a Bazel credential helper
// (https://github.com/EngFlow/credential-helper-spec), the same protocol
// Bazel uses, for uri. expires is zero when the helper doesn't say.
func RunCredentialHelper(ctx context.Context, helper, uri string) (headers map[string][]string, expires time.Time, err error) {
	return runCredentialHelper(ctx, helper, uri, os.Stderr)
}

func runCredentialHelper(ctx context.Context, helper, uri string, stderr io.Writer) (headers map[string][]string, expires time.Time, err error) {
	req, err := json.Marshal(map[string]string{"uri": uri})
	if err != nil {
		return nil, time.Time{}, err
	}
	cmd := exec.CommandContext(ctx, helper, "get") //nolint:gosec // G204: user-configured helper
	cmd.Stdin = bytes.NewReader(req)
	cmd.Stderr = stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, time.Time{}, fmt.Errorf("credential helper: %w", err)
	}
	var resp struct {
		Headers map[string][]string `json:"headers"`
		Expires time.Time           `json:"expires"`
	}
	if err := json.Unmarshal(out, &resp); err != nil {
		return nil, time.Time{}, fmt.Errorf("parse credential helper output: %w", err)
	}
	return resp.Headers, resp.Expires, nil
}

// TokenExpiry is when a JWT in a header value expires, or zero if the value
// isn't one. It only decides when to get a new token; nothing trusts it.
func TokenExpiry(value string) time.Time {
	fields := strings.Fields(value) // "Bearer <token>" or "<token>"
	if len(fields) == 0 {
		return time.Time{}
	}
	parts := strings.Split(fields[len(fields)-1], ".")
	if len(parts) != 3 {
		return time.Time{}
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return time.Time{}
	}
	var claims struct {
		Exp float64 `json:"exp"`
	}
	if json.Unmarshal(payload, &claims) != nil || claims.Exp <= 0 {
		return time.Time{}
	}
	return time.Unix(int64(claims.Exp), 0)
}

// HeadersExpiry is the earliest expiry of the JWTs in headers, or zero if
// there are none. Helpers that don't give "expires" often return a JWT.
func HeadersExpiry(headers map[string][]string) time.Time {
	var expires time.Time
	for _, values := range headers {
		if t := TokenExpiry(strings.Join(values, ",")); !t.IsZero() && (expires.IsZero() || t.Before(expires)) {
			expires = t
		}
	}
	return expires
}
