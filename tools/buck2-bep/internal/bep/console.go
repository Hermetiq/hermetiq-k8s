package bep

import (
	"bytes"
	"io"
	"sync"
)

// Console tees the build's stdout and stderr to the terminal and keeps what
// hasn't been reported yet.
type Console struct {
	mu             sync.Mutex
	Stdout, Stderr io.Writer
	out, err       bytes.Buffer
}

type teeWriter struct {
	c        *Console
	terminal io.Writer
	buf      *bytes.Buffer
}

func (w *teeWriter) Write(p []byte) (int, error) {
	w.c.mu.Lock()
	w.buf.Write(p)
	w.c.mu.Unlock()
	return w.terminal.Write(p)
}

// newConsole keeps unreported output only when buffer is set. Without a
// reporter nothing drains the buffers, so output goes straight through.
func newConsole(stdout, stderr io.Writer, buffer bool) *Console {
	c := &Console{Stdout: stdout, Stderr: stderr}
	if buffer {
		c.Stdout = &teeWriter{c: c, terminal: stdout, buf: &c.out}
		c.Stderr = &teeWriter{c: c, terminal: stderr, buf: &c.err}
	}
	return c
}

// take returns the output written since the last call. A multi-byte
// character cut off at the end stays buffered for the next call.
func (c *Console) take() (stdout, stderr string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return takeComplete(&c.out), takeComplete(&c.err)
}

// drain returns all remaining output, including any trailing partial UTF-8
// sequence once the build process has exited.
func (c *Console) drain() (stdout, stderr string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	stdout, stderr = c.out.String(), c.err.String()
	c.out.Reset()
	c.err.Reset()
	return stdout, stderr
}

func takeComplete(buf *bytes.Buffer) string {
	complete, rest := completeRunes(buf.Bytes())
	s := string(complete)
	rest = append([]byte(nil), rest...)
	buf.Reset()
	buf.Write(rest)
	return s
}
