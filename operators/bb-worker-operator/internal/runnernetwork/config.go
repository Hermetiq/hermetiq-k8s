// Package runnernetwork installs action egress isolation before starting bb_runner.
package runnernetwork

import (
	"errors"
	"math"
	"path/filepath"
)

// Config identifies the unprivileged action user and the trusted runner command.
type Config struct {
	UID     uint32
	Command []string
}

// Validate rejects identities and commands that cannot safely use UID isolation.
func (c Config) Validate() error {
	if c.UID == 0 || c.UID == math.MaxUint32 {
		return errors.New("action UID must be between 1 and 4294967294")
	}
	if len(c.Command) == 0 || !filepath.IsAbs(c.Command[0]) {
		return errors.New("runner command must start with an absolute executable path")
	}
	return nil
}
