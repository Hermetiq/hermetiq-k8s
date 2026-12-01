//go:build unix

// Package fsprobe reports whether a directory behaves like an ordinary POSIX
// filesystem. The tests log a report for TEST_TMPDIR and for each service's
// state directory, so a run on a Buildbarn worker shows which filesystem each
// one is on and why some services cannot keep state on the FUSE mount.
package fsprobe

import (
	"fmt"
	"os"
	"syscall"
)

// maxUnixSocketPath is the longest path bind(2) accepts for a UNIX domain
// socket on Linux: sun_path is 108 bytes including the terminating NUL.
// macOS allows 103.
const maxUnixSocketPath = 107

// Report describes one directory.
type Report struct {
	Dir string
	// FSType is the filesystem name, such as "fuse", "overlay", "tmpfs" or
	// "apfs".
	FSType string
	// OwnerUID is the owner reported for a directory this process creates.
	OwnerUID uint32
	// Mode is the permission bits reported after chmod 0700.
	Mode os.FileMode
}

// Probe creates and removes a scratch directory inside dir.
func Probe(dir string) (Report, error) {
	r := Report{Dir: dir}
	fsType, err := fsTypeName(dir)
	if err != nil {
		return r, fmt.Errorf("statfs %s: %w", dir, err)
	}
	r.FSType = fsType

	scratch, err := os.MkdirTemp(dir, "fsprobe")
	if err != nil {
		return r, err
	}
	defer os.RemoveAll(scratch)
	if err := os.Chmod(scratch, 0o700); err != nil {
		return r, err
	}
	fi, err := os.Stat(scratch)
	if err != nil {
		return r, err
	}
	r.OwnerUID = fi.Sys().(*syscall.Stat_t).Uid
	r.Mode = fi.Mode().Perm()
	return r, nil
}

// OwnedByMe reports whether new directories belong to the current user.
func (r Report) OwnedByMe() bool { return int(r.OwnerUID) == os.Geteuid() }

// Private reports whether chmod 0700 removed group and other access.
func (r Report) Private() bool { return r.Mode&0o077 == 0 }

// SocketPathRoom is how many bytes a socket file name inside Dir may use.
func (r Report) SocketPathRoom() int { return maxUnixSocketPath - len(r.Dir) - 1 }

func (r Report) String() string {
	return fmt.Sprintf("%s: fs=%s, path %d bytes (%d left for a socket name), "+
		"new dir owner uid=%d (me=%d), mode after chmod 0700=%#o",
		r.Dir, r.FSType, len(r.Dir), r.SocketPathRoom(),
		r.OwnerUID, os.Geteuid(), r.Mode)
}
