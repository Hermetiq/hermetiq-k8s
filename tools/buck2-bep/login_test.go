package main

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestParseHTTPHeaders(t *testing.T) {
	names, vars := parseHTTPHeaders("X-Token: $TOKEN, Authorization: Bearer $AUTH_1 , x-fixed: literal, x-two: $A$B, $X: y, bad")
	if want := []string{"x-token", "authorization", "x-fixed", "x-two", "$x"}; !reflect.DeepEqual(names, want) {
		t.Errorf("names %q, want %q", names, want)
	}
	want := []headerVar{{name: "x-token", variable: "TOKEN"}, {name: "authorization", prefix: "Bearer ", variable: "AUTH_1"}}
	if !reflect.DeepEqual(vars, want) {
		t.Errorf("vars %+v, want %+v", vars, want)
	}
	// Buck2 sends ${VAR} as it is written.
	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)
	if _, vars := parseHTTPHeaders("x-token: ${TOKEN}"); len(vars) != 0 || !strings.Contains(buf.String(), "not ${VAR}") {
		t.Errorf("${TOKEN} gave %+v and logged %q", vars, buf.String())
	}
}

func TestFill(t *testing.T) {
	_, vars := parseHTTPHeaders("x-token: $TOKEN, Authorization: Bearer $AUTH")
	env, unused := fill(vars, map[string][]string{
		"X-Token":       {"t1"},
		"authorization": {"Bearer a1"},
		"x-extra":       {"e"},
	})
	if want := []string{"AUTH=a1", "TOKEN=t1"}; !reflect.DeepEqual(env, want) {
		t.Errorf("env %q, want %q", env, want)
	}
	if want := []string{"x-extra"}; !reflect.DeepEqual(unused, want) {
		t.Errorf("unused %q, want %q", unused, want)
	}
	// A value without the prefix that http_headers has can't be split.
	if env, unused := fill(vars, map[string][]string{"authorization": {"Basic a1"}}); env != nil || len(unused) != 1 {
		t.Errorf("Basic for Bearer gave %q, %q", env, unused)
	}
}

func jwt(exp int64) string {
	enc := base64.RawURLEncoding.EncodeToString
	return enc([]byte(`{"alg":"none"}`)) + "." + enc(fmt.Appendf(nil, `{"exp":%d}`, exp)) + ".sig"
}

func TestTokenExpiry(t *testing.T) {
	for value, want := range map[string]int64{
		jwt(1797888496):             1797888496,
		"Bearer " + jwt(1797888496): 1797888496,
		jwt(0):                      0,
		"opaque-token":              0,
		"a.!!!.c":                   0,
		"":                          0,
	} {
		got := tokenExpiry(value)
		if (want == 0) != got.IsZero() || want != 0 && got.Unix() != want {
			t.Errorf("%q: %v, want %d", value, got, want)
		}
	}
}

func TestRemoteHost(t *testing.T) {
	for in, want := range map[string]string{"re.example:443": "re.example:443", "grpc://re.example:443": "re.example:443", "https://re.example/x": "re.example"} {
		if got := remoteHost(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// fakeBuck2 is a buck2 that keeps its daemon's ID in a file, and logs kill
// and server, with the token that server would start the daemon with.
const fakeBuck2 = `#!/bin/sh
s=$FAKE_STATE
if [ "$1" = --isolation-dir ]; then echo "$2" > "$s/isolation"; shift 2; fi
case "$1" in
status)
  if [ -f "$s/daemon" ]; then
    printf '{"daemon_constraints":{"daemon_id":"%s"},"active_commands":[%s],"process_info":{"auth_token":"secret"}}\n' "$(cat "$s/daemon")" "$(cat "$s/active" 2>/dev/null)"
  else
    echo "no buckd running"
  fi ;;
kill) echo kill >> "$s/calls"; rm -f "$s/daemon" ;;
server)
  echo "server $TOKEN" >> "$s/calls"
  n=$(($(cat "$s/count" 2>/dev/null || echo 0) + 1)); echo $n > "$s/count"
  printf '00000000-0000-4000-8000-%012d\n' $n > "$s/daemon" ;;
esac
`

type loginTest struct {
	t      *testing.T
	state  string
	b      *buck2Build
	helper string
}

func newLoginTest(t *testing.T, args ...string) *loginTest {
	dir := t.TempDir()
	buck2 := filepath.Join(dir, "buck2")
	helper := filepath.Join(dir, "helper")
	write := func(path, content string) {
		if err := os.WriteFile(path, []byte(content), 0o700); err != nil { //nolint:gosec // G306: it has to be executable
			t.Fatal(err)
		}
	}
	write(buck2, fakeBuck2)
	write(helper, "#!/bin/sh\ncat > \"$FAKE_STATE/helper-request\"\necho \"{\\\"headers\\\":{\\\"x-token\\\":[\\\"$HELPER_TOKEN\\\"]}}\"\n")
	t.Setenv("FAKE_STATE", dir)
	t.Setenv("HELPER_TOKEN", "t1")
	_, vars := parseHTTPHeaders("x-token: $TOKEN")
	return &loginTest{t: t, state: dir, helper: helper, b: &buck2Build{
		cmd:     parseCommand(append([]string{buck2, "build", "//a:b"}, args...)),
		daemons: daemonRecords(filepath.Join(dir, "records")),
		remote:  remoteConfig{engine: "re.example:443", tls: true, headerNames: []string{"x-token"}, headerVars: vars},
	}}
}

func (l *loginTest) read(name string) string {
	data, _ := os.ReadFile(filepath.Join(l.state, name))
	return strings.TrimSpace(string(data))
}

// login logs in and returns the environment, what buck2 was asked to do and
// what the wrapper logged.
func (l *loginTest) login() (env []string, calls, logged string) {
	_ = os.Remove(filepath.Join(l.state, "calls"))
	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)
	env = l.b.login(l.t.Context(), l.helper)
	return env, l.read("calls"), buf.String()
}

func TestLoginStartsAndReusesTheDaemon(t *testing.T) {
	l := newLoginTest(t)
	env, calls, _ := l.login()
	if want := []string{"TOKEN=t1"}; !reflect.DeepEqual(env, want) {
		t.Errorf("env %q, want %q", env, want)
	}
	if calls != "server t1" {
		t.Errorf("with no daemon: %q, want it started with the token", calls)
	}
	if got := l.read("helper-request"); got != `{"uri":"https://re.example:443"}` {
		t.Errorf("the helper was asked %s", got)
	}
	id := l.read("daemon")
	if got, ok := l.b.daemons.login(id); !ok || time.Until(got.expires) < 29*time.Minute {
		t.Errorf("daemon %s recorded with %v, %v; want the 30 minutes of a token without an expiry", id, got.expires, ok)
	}

	t.Setenv("HELPER_TOKEN", "t2")
	env, calls, _ = l.login()
	if calls != "" || !reflect.DeepEqual(env, []string{"TOKEN=t2"}) {
		t.Errorf("with a fresh token in the daemon: %q and env %q, want no restart and the new token for new daemons", calls, env)
	}
}

func TestLoginRestartsTheDaemon(t *testing.T) {
	for _, tt := range []struct {
		name    string
		expires time.Duration // left in the recorded daemon's token; 0 for none
		active  string
		want    string
	}{
		{"a daemon it didn't start", 0, "", "kill\nserver t1"},
		{"a token about to expire", 10 * time.Minute, "", "kill\nserver t1"},
		{"an expired token", -time.Minute, "", "kill\nserver t1"},
		{"a valid token", time.Hour, "", ""},
		{"other commands running", 0, `{"id":1}`, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			l := newLoginTest(t)
			const id = "00000000-0000-4000-8000-000000000099"
			if err := os.WriteFile(filepath.Join(l.state, "daemon"), []byte(id), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(l.state, "active"), []byte(tt.active), 0o600); err != nil {
				t.Fatal(err)
			}
			if tt.expires != 0 {
				l.b.daemons.record(id, daemonLogin{expires: time.Now().Add(tt.expires)})
			}
			env, calls, logged := l.login()
			if calls != tt.want || len(env) != 1 {
				t.Errorf("buck2 was asked %q, want %q; env %q", calls, tt.want, env)
			}
			if tt.active != "" && !strings.Contains(logged, "other commands") {
				t.Errorf("logged %q, want why the daemon wasn't restarted", logged)
			}
		})
	}
}

func TestLoginUsesTheTokensExpiry(t *testing.T) {
	l := newLoginTest(t)
	exp := time.Now().Add(time.Hour).Unix()
	t.Setenv("HELPER_TOKEN", jwt(exp))
	l.login()
	if got, _ := l.b.daemons.login(l.read("daemon")); got.expires.Unix() != exp {
		t.Errorf("recorded %v, want the token's exp %v", got.expires, time.Unix(exp, 0))
	}
}

// An API key outlives any build, so the daemon is only restarted for another key.
func TestLoginKeepsTheDaemonWithAnAPIKey(t *testing.T) {
	key := func(id, secret string) string {
		return "hmq_" + strings.Repeat(id, 32) + "_" + strings.Repeat(secret, 64)
	}
	l := newLoginTest(t)
	first, second := key("a", "1"), key("b", "2")
	for _, tt := range []struct{ name, token, want string }{
		{"no daemon", first, "server " + first},
		{"the same key", first, ""},
		{"another key", second, "kill\nserver " + second},
		{"a token", "t1", "kill\nserver t1"},
		{"a key again", first, "kill\nserver " + first},
	} {
		t.Setenv("HELPER_TOKEN", tt.token)
		_, calls, logged := l.login()
		if calls != tt.want {
			t.Errorf("%s: buck2 was asked %q, want %q", tt.name, calls, tt.want)
		}
		record := l.read("records/" + l.read("daemon"))
		if secret := strings.Repeat("1", 64); strings.Contains(logged+record, secret) {
			t.Errorf("%s: the key's secret was logged or recorded", tt.name)
		}
	}
	if got, _ := l.b.daemons.login(l.read("daemon")); time.Until(got.expires) < 24*time.Hour {
		t.Errorf("an API key was given until %v", got.expires)
	}

	l.b.remote.headerNames, l.b.remote.headerVars = nil, nil
	if _, _, logged := l.login(); !strings.Contains(logged, `x-token: $HERMETIQ_API_KEY"`) {
		t.Errorf("logged %q, want how to send the key", logged)
	}
}

func TestLoginUsesTheIsolationDir(t *testing.T) {
	l := newLoginTest(t, "--isolation-dir", "ci")
	l.login()
	if got := l.read("isolation"); got != "ci" {
		t.Errorf("isolation dir %q, want ci", got)
	}
}

func TestNoLogin(t *testing.T) {
	for _, tt := range []struct {
		name   string
		change func(*loginTest)
		logged string
	}{
		{"no helper", func(l *loginTest) { l.helper = "" }, ""},
		{"no remote", func(l *loginTest) { l.b.remote.engine = "" }, ""},
		{"plaintext", func(l *loginTest) { l.b.remote.tls = false }, "tls is false"},
		{"no http_headers", func(l *loginTest) { l.b.remote.headerNames, l.b.remote.headerVars = nil, nil }, `Set "http_headers = x-token: $HERMETIQ_TOKEN"`},
		{"a literal value", func(l *loginTest) { l.b.remote.headerVars = nil }, ""},
		{"a failing helper", func(l *loginTest) { l.helper = "/bin/false" }, "can't log Buck2 in"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			l := newLoginTest(t)
			tt.change(l)
			env, calls, logged := l.login()
			if env != nil || calls != "" {
				t.Errorf("env %q, buck2 asked %q; want neither", env, calls)
			}
			if tt.logged == "" && logged != "" || !strings.Contains(logged, tt.logged) {
				t.Errorf("logged %q, want %q", logged, tt.logged)
			}
			if strings.Contains(logged, "t1") {
				t.Errorf("logged the token: %q", logged)
			}
		})
	}
}

func TestDaemonRecords(t *testing.T) {
	r := daemonRecords(t.TempDir())
	const old, current = "00000000-0000-4000-8000-000000000001", "00000000-0000-4000-8000-000000000002"
	r.record(old, daemonLogin{expires: time.Now().Add(-2 * recordsKept)})
	r.record(current, daemonLogin{expires: time.Now().Add(time.Hour)})
	if _, ok := r.login(old); ok {
		t.Error("a record long past its token was kept")
	}
	if _, ok := r.login(current); !ok {
		t.Error("the new record is missing")
	}
	r.record("../escape", daemonLogin{expires: time.Now()})
	if _, err := os.Stat(filepath.Join(string(r), "..", "escape")); err == nil {
		t.Error("a daemon ID that isn't a UUID was used as a file name")
	}
	if _, ok := daemonRecords("").login(current); ok {
		t.Error("no records directory found a record")
	}
}

// TestWrapperLogsBuck2In runs the wrapper with a credential helper: the build
// and the daemon get the token, and a program that buck2 run starts doesn't.
func TestWrapperLogsBuck2In(t *testing.T) {
	l := newLoginTest(t)
	buck2 := l.b.cmd.args[0]
	script := strings.Replace(fakeBuck2, "case \"$1\" in\n", `case "$1 $2" in
"audit config") echo '{"buck2_re_client.address":"re.example:443","buck2_re_client.http_headers":"x-token: $TOKEN"}'; exit ;;
esac
case "$1" in
build) echo "build TOKEN=$TOKEN" >> "$s/calls" ;;
run)
  file=${2#--command-args-file=}
  echo "run TOKEN=$TOKEN" >> "$s/calls"
  printf '{"argv":["sh","-c","echo program TOKEN=$TOKEN"],"envp":{"PATH":"/usr/bin:/bin","TOKEN":"%s"}}' "$TOKEN" > "$file" ;;
`, 1)
	if err := os.WriteFile(buck2, []byte(script), 0o700); err != nil { //nolint:gosec // G306: it has to be executable
		t.Fatal(err)
	}
	wrapper := func(args ...string) string {
		cmd := exec.Command(os.Args[0], append([]string{"--credential_helper=" + l.helper, "--"}, args...)...) //nolint:gosec // G204: this test binary
		cmd.Dir = l.state
		cmd.Env = append(os.Environ(), beWrapperEnv+"=1", "TMPDIR="+l.state, "XDG_CACHE_HOME="+l.state, "HOME="+l.state)
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	wrapper(buck2, "build", "//a:b")
	if got := l.read("calls"); got != "server t1\nbuild TOKEN=t1" {
		t.Errorf("buck2 was asked %q", got)
	}
	_ = os.Remove(filepath.Join(l.state, "calls"))
	out := wrapper(buck2, "run", "//a:b")
	if got := l.read("calls"); got != "run TOKEN=t1" {
		t.Errorf("buck2 was asked %q, want the daemon reused", got)
	}
	if strings.TrimSpace(out) != "program TOKEN=" {
		t.Errorf("the program printed %q, want no token", out)
	}
}
