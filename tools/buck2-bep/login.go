package main

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Hermetiq/hermetiq-k8s/tools/buck2-bep/internal/bep"
)

// Buck2 can't run a credential helper. It sends the headers in
// [buck2_re_client] http_headers with every remote request, and replaces each
// $VAR in them with that variable from the environment its daemon started
// with. The daemon keeps that value for as long as it runs, and ignores
// http_headers given with -c.
//
// So with --credential_helper, the wrapper runs the helper for the remote
// address, sets the variables that http_headers names to the helper's header
// values, and starts a new daemon with them when the running one may not have
// a valid token. It records the daemons it started, and when their token
// expires, but never the token itself.
//
// A Hermetiq API key has no expiry that the wrapper can see. A daemon keeps
// its key until the helper gives another one.

// tokenMargin is how long a daemon's token must still be valid for the build
// to use that daemon, rather than a new one with a new token.
const tokenMargin = 15 * time.Minute

// apiKeyLifetime is how long a daemon started with an API key is used. It only
// bounds how long its record is kept.
const apiKeyLifetime = 30 * 24 * time.Hour

// apiKey is a Hermetiq API key. The part it captures is the key's ID, which
// isn't secret.
var apiKey = regexp.MustCompile(`^hmq_([0-9a-f]{32})_[0-9a-f]{64}$`)

// headerVar is a header in http_headers whose value holds one variable.
type headerVar struct {
	name, prefix, variable, suffix string
}

// envVarRef is how Buck2 finds variables in http_headers.
var envVarRef = regexp.MustCompile(`\$[a-zA-Z_][a-zA-Z_0-9]*`)

// parseHTTPHeaders reads http_headers the way Buck2 does: "Name: value"
// entries separated by commas. It keeps only the header names and the
// variables, never a value written in the file.
func parseHTTPHeaders(httpHeaders string) (names []string, vars []headerVar) {
	for entry := range strings.SplitSeq(httpHeaders, ",") {
		name, value, ok := strings.Cut(entry, ":")
		name, value = strings.TrimSpace(name), strings.TrimSpace(value)
		if !ok || name == "" {
			continue
		}
		names = append(names, strings.ToLower(name))
		if strings.Contains(value, "${") {
			log.Printf("Buck2 sends the %s header with \"${\" in it: http_headers takes $VAR, not ${VAR}", name)
		}
		refs := envVarRef.FindAllStringIndex(value, -1)
		if len(refs) != 1 || strings.Contains(name, "$") {
			continue
		}
		at := refs[0]
		vars = append(vars, headerVar{
			name:     strings.ToLower(name),
			prefix:   value[:at[0]],
			variable: value[at[0]+1 : at[1]],
			suffix:   value[at[1]:],
		})
	}
	return names, vars
}

// fill sets the variables of vars from the credential helper's headers. It
// returns them as NAME=value, and the names of helper headers it couldn't put
// anywhere.
func fill(vars []headerVar, headers map[string][]string) (env, unused []string) {
	for name, values := range headers {
		value := strings.Join(values, ",")
		used := false
		for _, v := range vars {
			if !strings.EqualFold(v.name, name) {
				continue
			}
			rest, hasPrefix := strings.CutPrefix(value, v.prefix)
			rest, hasSuffix := strings.CutSuffix(rest, v.suffix)
			if hasPrefix && hasSuffix && rest != "" {
				env = append(env, v.variable+"="+rest)
				used = true
			} else {
				log.Printf("the credential helper's %s header doesn't fit %q in http_headers", name, v.prefix+"$"+v.variable+v.suffix)
			}
		}
		if !used {
			unused = append(unused, strings.ToLower(name))
		}
	}
	slices.Sort(env)
	slices.Sort(unused)
	return env, unused
}

// tokenExpiry is when a JWT in a header value expires, or zero if the value
// isn't one. It only decides when to get a new token; nothing trusts it.
func tokenExpiry(value string) time.Time {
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

// apiKeyID is the ID of the Hermetiq API key in the helper's headers, or empty
// if there is none.
func apiKeyID(headers map[string][]string) string {
	for _, values := range headers {
		for _, value := range values {
			if m := apiKey.FindStringSubmatch(value); m != nil {
				return m[1]
			}
		}
	}
	return ""
}

// remoteHost is the host and port of a Buck2 remote address, which may start
// with a scheme.
func remoteHost(address string) string {
	if _, rest, ok := strings.Cut(address, "://"); ok {
		address = rest
	}
	host, _, _ := strings.Cut(address, "/")
	return host
}

// login gives Buck2's daemon the credential helper's headers, and returns the
// variables to set for every Buck2 command. It returns nil if there is nothing
// to do or it can't log in; the build then runs without its help.
func (b *buck2Build) login(ctx context.Context, helper string) []string {
	address := cmp.Or(b.remote.engine, b.remote.cache, b.remote.cas)
	if helper == "" || address == "" {
		return nil
	}
	if !b.remote.tls {
		log.Print("not giving Buck2 the credential helper's headers: [buck2_re_client] tls is false")
		return nil
	}
	headers, expires, err := bep.RunCredentialHelper(ctx, helper, "https://"+remoteHost(address))
	if err != nil {
		log.Printf("can't log Buck2 in: %v", err)
		return nil
	}
	keyID, variable := apiKeyID(headers), "HERMETIQ_TOKEN"
	if keyID != "" {
		variable = "HERMETIQ_API_KEY"
	}
	env, unused := fill(b.remote.headerVars, headers)
	for _, name := range unused {
		if !slices.Contains(b.remote.headerNames, name) {
			log.Printf("Buck2 doesn't send the credential helper's %s header. Set \"http_headers = %s: $%s\" in [buck2_re_client], and buck2-bep sets %s.", name, name, variable, variable)
		}
	}
	if len(env) == 0 {
		return nil
	}
	if expires.IsZero() {
		for _, values := range headers {
			if t := tokenExpiry(strings.Join(values, ",")); !t.IsZero() && (expires.IsZero() || t.Before(expires)) {
				expires = t
			}
		}
	}
	if expires.IsZero() {
		lifetime := bep.HelperCacheDuration
		if keyID != "" {
			lifetime = apiKeyLifetime
		}
		expires = time.Now().Add(lifetime)
	}
	b.restartDaemon(ctx, env, daemonLogin{expires: expires, keyID: keyID})
	return env
}

// daemon is what the wrapper needs from "buck2 status".
type daemon struct {
	id     string
	active int
}

// status returns the running daemon, or nil if there is none. Its output also
// holds the daemon's own auth token, so none of it is logged.
func (b *buck2Build) status(ctx context.Context) (*daemon, error) {
	out, err := b.buck2(ctx, nil, b.global("status")...)
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(strings.TrimSpace(string(out)), "{") {
		return nil, nil // "no buckd running"
	}
	var s struct {
		Constraints struct {
			DaemonID string `json:"daemon_id"`
		} `json:"daemon_constraints"`
		Active []json.RawMessage `json:"active_commands"`
	}
	if err := json.Unmarshal(out, &s); err != nil {
		return nil, err
	}
	if _, err := uuid.Parse(s.Constraints.DaemonID); err != nil {
		return nil, errors.New("buck2 status gave no daemon ID")
	}
	return &daemon{id: s.Constraints.DaemonID, active: len(s.Active)}, nil
}

// global puts the command's --isolation-dir, which picks the daemon, before
// a subcommand.
func (b *buck2Build) global(args ...string) []string {
	if dir := b.cmd.flag("--isolation-dir"); dir != "" {
		return append([]string{"--isolation-dir", dir}, args...)
	}
	return args
}

// restartDaemon starts a daemon with env unless the running one was started
// by the wrapper with the same API key, or with a token that is still valid
// for tokenMargin.
func (b *buck2Build) restartDaemon(ctx context.Context, env []string, login daemonLogin) {
	running, err := b.status(ctx)
	if err != nil {
		log.Printf("can't tell whether Buck2's daemon is logged in: %v", err)
		return
	}
	if running != nil {
		if l, ok := b.daemons.login(running.id); ok && l.keyID == login.keyID && time.Until(l.expires) > tokenMargin {
			return
		}
		if running.active > 0 {
			log.Print("Buck2's daemon may not have a valid login, but it is running other commands, so buck2-bep doesn't restart it. If this build is refused, run it again once they finish.")
			return
		}
		log.Print("restarting Buck2's daemon with a new login")
		if _, err := b.buck2(ctx, nil, b.global("kill")...); err != nil {
			log.Printf("can't stop Buck2's daemon: %v", err)
			return
		}
	}
	if _, err := b.buck2(ctx, env, b.global("server")...); err != nil {
		log.Printf("can't start Buck2's daemon: %v", err)
		return
	}
	if started, err := b.status(ctx); err == nil && started != nil {
		b.daemons.record(started.id, login)
	}
}

// daemonLogin is what the wrapper remembers about the login that it started a
// daemon with.
type daemonLogin struct {
	expires time.Time
	keyID   string // of an API key, or empty for a token
}

// daemonRecords holds the daemonLogin of each daemon in its own file: when it
// expires, followed by the ID of the API key, if any.
type daemonRecords string

// recordsKept is how long a record outlives its token, in case a clock
// changes. Records older than that are removed.
const recordsKept = 24 * time.Hour

func defaultDaemonRecords() daemonRecords {
	dir, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return daemonRecords(filepath.Join(dir, "buck2-bep", "daemons"))
}

func (r daemonRecords) login(id string) (daemonLogin, bool) {
	if r == "" || uuid.Validate(id) != nil {
		return daemonLogin{}, false
	}
	data, err := os.ReadFile(filepath.Join(string(r), id))
	if err != nil {
		return daemonLogin{}, false
	}
	expires, keyID, _ := strings.Cut(strings.TrimSpace(string(data)), " ")
	t, err := time.Parse(time.RFC3339, expires)
	return daemonLogin{expires: t, keyID: keyID}, err == nil
}

func (r daemonRecords) record(id string, login daemonLogin) {
	if r == "" || uuid.Validate(id) != nil {
		return
	}
	dir := string(r)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		log.Printf("can't record Buck2's daemon: %v", err)
		return
	}
	if err := os.WriteFile(filepath.Join(dir, id), []byte(strings.TrimSpace(login.expires.UTC().Format(time.RFC3339)+" "+login.keyID)+"\n"), 0o600); err != nil {
		log.Printf("can't record Buck2's daemon: %v", err)
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if l, ok := r.login(e.Name()); ok && time.Since(l.expires) > recordsKept {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}
