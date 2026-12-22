//go:build !linux

package runnernetwork

import "errors"

// Launch is unavailable outside Linux.
func Launch(config Config) error {
	if err := config.Validate(); err != nil {
		return err
	}
	return errors.New("runner network isolation requires Linux")
}
