package fsprobe

import (
	"fmt"
	"syscall"
)

// Superblock magic numbers from linux/magic.h.
var linuxFSTypes = map[int64]string{
	0x65735546: "fuse",
	0x794c7630: "overlay",
	0x01021994: "tmpfs",
	0xef53:     "ext4",
	0x58465342: "xfs",
	0x6969:     "nfs",
}

func fsTypeName(dir string) (string, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return "", err
	}
	if name, ok := linuxFSTypes[int64(st.Type)]; ok {
		return name, nil
	}
	return fmt.Sprintf("%#x", st.Type), nil
}
