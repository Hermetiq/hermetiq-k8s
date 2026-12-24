package main

import (
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

// program is what "buck2 run" starts after the build. The wrapper has Buck2
// write it to a file, and starts it once the build has been reported. It then
// has the terminal, the signals and the exit code to itself, and the build in
// Hermetiq ends when the build does, as with "bazel run".
type program struct {
	file  string // written by Buck2
	chdir string
	// unset holds variables that the wrapper gave Buck2 and the program
	// mustn't get, such as a token.
	unset []string
}

// deferProgram returns c changed to write its program to a file. prog is nil if
// c doesn't start one.
func deferProgram(c command) (_ command, prog *program, err error) {
	if c.subcommand != "run" || c.has("--emit-shell") || c.flag("--command-args-file") != "" {
		return c, nil, nil
	}
	dir, err := os.MkdirTemp("", "buck2-bep-run-")
	if err != nil {
		return c, nil, err
	}
	prog = &program{file: filepath.Join(dir, "program.json"), chdir: c.flag("--chdir")}
	// Buck2 doesn't take --chdir together with --command-args-file.
	args := append([]string{}, c.args[:c.chdirAt]...)
	args = append(args, c.args[c.chdirEnd:]...)
	c = parseCommand(args)
	return parseCommand(c.insert("--command-args-file=" + prog.file)), prog, nil
}

func (p *program) remove() { _ = os.RemoveAll(filepath.Dir(p.file)) }

// exec replaces the wrapper with the program. It returns only if that fails.
func (p *program) exec(id string) error {
	data, err := os.ReadFile(p.file)
	p.remove()
	if err != nil {
		return err
	}
	var written struct {
		Argv []string          `json:"argv"`
		Env  map[string]string `json:"envp"`
	}
	if err := json.Unmarshal(data, &written); err != nil {
		return err
	}
	if len(written.Argv) == 0 {
		return fmt.Errorf("%s names no program", p.file)
	}
	// Buck2 sets this for the programs it starts.
	env := maps.Clone(written.Env)
	if env == nil {
		env = map[string]string{}
	}
	env["BUCK_RUN_BUILD_ID"] = id
	for _, name := range p.unset {
		delete(env, name)
	}
	environ := make([]string, 0, len(env))
	for k, v := range env {
		environ = append(environ, k+"="+v)
	}
	if p.chdir != "" {
		if err := os.Chdir(p.chdir); err != nil {
			return err
		}
	}
	path, err := exec.LookPath(written.Argv[0])
	if err != nil {
		return err
	}
	return syscall.Exec(path, written.Argv, environ) //nolint:gosec // G204: the program the user asked to run
}

// finish starts the program if the build worked, and otherwise returns the
// build's exit code.
func (p *program) finish(id string, buildExitCode int) int {
	if buildExitCode != 0 {
		p.remove()
		return buildExitCode
	}
	log.Printf("can't start the program: %v", p.exec(id))
	return 1
}
