package proxy

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// Like ssh, the proxy refuses files that someone other than the user could
// change: whoever can change the helper or the config can run code as the
// user, or send the user's token somewhere else.

// owner is the user ID that owns info, or -1 where the platform doesn't say.
func owner(info fs.FileInfo) int {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return int(st.Uid)
	}
	return -1
}

// checkOwner allows files owned by the user, and by root where root is
// allowed.
func checkOwner(path string, info fs.FileInfo, allowRoot bool) error {
	uid := owner(info)
	if uid == -1 || uid == os.Getuid() || (allowRoot && uid == 0) {
		return nil
	}
	return fmt.Errorf("%s belongs to user ID %d, not to you", path, uid)
}

// checkPrivateDir requires dir to be the user's, and closed to everyone else.
func checkPrivateDir(dir string) error {
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", dir)
	}
	if err := checkOwner(dir, info, false); err != nil {
		return err
	}
	if info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%s is open to other users (mode %04o): run chmod 700 %s", dir, info.Mode().Perm(), dir)
	}
	return nil
}

// checkPrivateFile requires a file holding a key to be readable only by the
// user.
func checkPrivateFile(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if err := checkOwner(path, info, false); err != nil {
		return err
	}
	if info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%s is open to other users (mode %04o): run chmod 600 %s", path, info.Mode().Perm(), path)
	}
	return nil
}

// checkNotWritableByOthers requires path, and the directory holding it, to be
// changeable only by the user or root.
func checkNotWritableByOthers(path string) error {
	for i, p := range []string{path, filepath.Dir(path)} {
		info, err := os.Stat(p)
		if err != nil {
			return err
		}
		if err := checkOwner(p, info, true); err != nil {
			return err
		}
		mode := info.Mode()
		// A shared directory such as /tmp is fine when it is sticky: others
		// can't replace files in it that they don't own.
		if i == 1 && mode&fs.ModeSticky != 0 {
			continue
		}
		if mode.Perm()&0o022 != 0 {
			return fmt.Errorf("%s can be changed by other users (mode %04o): run chmod go-w %s", p, mode.Perm(), p)
		}
	}
	return nil
}

// checkHelper checks the credential helper before the proxy runs it.
func checkHelper(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("credential helper: %w", err)
	}
	if info.IsDir() || info.Mode().Perm()&0o100 == 0 {
		return errors.New("credential helper " + path + " is not an executable file")
	}
	if err := checkNotWritableByOthers(path); err != nil {
		return fmt.Errorf("credential helper: %w", err)
	}
	return nil
}

// writePrivate writes a file only the user can read, replacing any file
// already there.
func writePrivate(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
