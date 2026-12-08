//go:build unix

package traffic

import (
	"fmt"
	"os"
	"syscall"
)

const (
	noFollow      = syscall.O_NOFOLLOW
	nonBlock      = syscall.O_NONBLOCK | syscall.O_NOCTTY
	restrictModes = true
)

// checkKeyFile refuses anything but a regular file with a single link: a hard
// link shares its inode with a file elsewhere.
func checkKeyFile(fi os.FileInfo) error {
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file (%s)", caKeyName, fi.Mode().Type())
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("%s: no link count", caKeyName)
	}
	if st.Nlink != 1 {
		return fmt.Errorf("%s has %d links: a hard link shares its mode with another file", caKeyName, st.Nlink)
	}
	return nil
}

func linkCount(fi os.FileInfo) uint64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Nlink)
	}
	return 0
}

// keepOwner gives f the owner of fi, when it is not this process's.
func keepOwner(f *os.File, fi os.FileInfo) error {
	st := fi.Sys().(*syscall.Stat_t)
	if int(st.Uid) == os.Geteuid() && int(st.Gid) == os.Getegid() {
		return nil
	}
	return f.Chown(int(st.Uid), int(st.Gid))
}
