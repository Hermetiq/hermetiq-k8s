package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The test binary is buck2-bep when this is set.
const beWrapperEnv = "BUCK2_BEP_TEST_BE_WRAPPER"

func TestMain(m *testing.M) {
	if os.Getenv(beWrapperEnv) != "" {
		main()
	}
	os.Exit(m.Run())
}

func TestDeferProgram(t *testing.T) {
	for _, tt := range []struct{ command, want, chdir string }{
		{"buck2 run //a:b -- --chdir x", "buck2 run FILE //a:b -- --chdir x", ""},
		{"buck2 run --chdir sub -c a.b=c //a:b", "buck2 run FILE -c a.b=c //a:b", "sub"},
		{"buck2 run //a:b --chdir=sub --keep-going", "buck2 run FILE //a:b --keep-going", "sub"},
		{"buck2 run //a:b prog-arg --emit-shell", "buck2 run FILE //a:b prog-arg --emit-shell", ""},
		{"buck2 run --emit-shell //a:b", "", ""},
		{"buck2 run --command-args-file f //a:b", "", ""},
		{"buck2 build //a:b", "", ""},
	} {
		c, prog, err := deferProgram(parseCommand(strings.Fields(tt.command)))
		if err != nil {
			t.Fatal(err)
		}
		got := strings.Join(c.args, " ")
		if prog == nil {
			if tt.want != "" || got != tt.command {
				t.Errorf("%s: became %q without a program", tt.command, got)
			}
			continue
		}
		prog.remove()
		if got = strings.Replace(got, "--command-args-file="+prog.file, "FILE", 1); got != tt.want || prog.chdir != tt.chdir {
			t.Errorf("%s: became %q in %q, want %q in %q", tt.command, got, prog.chdir, tt.want, tt.chdir)
		}
	}
}

func TestProgramReplacesTheWrapper(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	// Writes the program to the file as Buck2 does, or fails the build.
	buck2 := filepath.Join(dir, "buck2")
	script := `#!/bin/sh
[ -z "$FAIL_BUILD" ] || exit 3
file=${2#--command-args-file=}
cat > "$file" <<'EOF'
{"path":"sh","argv":["sh","-c","read x; echo \"$x $GREETING $BUCK_RUN_BUILD_ID $(basename \"$PWD\") \"; exit 7"],"envp":{"GREETING":"hi","PATH":"/usr/bin:/bin"},"is_fix_script":false}
EOF
`
	if err := os.WriteFile(buck2, []byte(script), 0o700); err != nil { //nolint:gosec // G306: it has to be executable
		t.Fatal(err)
	}
	const id = "11111111-1111-4111-8111-111111111111"
	run := func(env ...string) (string, int) {
		cmd := exec.Command(os.Args[0], "--", buck2, "run", "--chdir", "sub", "//a:b") //nolint:gosec // G204: this test binary
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), append(env, beWrapperEnv+"=1", invocationIDEnv+"="+id, "TMPDIR="+dir)...)
		cmd.Stdin = strings.NewReader("typed\n")
		cmd.Stderr = os.Stderr
		out, err := cmd.Output()
		if exitErr := (*exec.ExitError)(nil); err != nil && !errors.As(err, &exitErr) {
			t.Fatal(err)
		}
		return string(out), cmd.ProcessState.ExitCode()
	}
	out, code := run()
	if want := "typed hi " + id + " sub "; !strings.HasPrefix(out, want) || code != 7 {
		t.Errorf("output %q, exit %d, want %q and the program's exit code", out, code, want)
	}
	if out, code := run("FAIL_BUILD=1"); out != "" || code != 3 {
		t.Errorf("output %q, exit %d after a failed build, want only Buck2's exit code", out, code)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "buck2-bep-*")); len(left) != 0 {
		t.Errorf("left behind %q", left)
	}
}
