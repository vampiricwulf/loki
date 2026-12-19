//go:build !windows

package media

import "golang.org/x/sys/unix"

func freeSpaceIn(dir string) (uint64, error) {
	var s unix.Statfs_t
	err := unix.Statfs(dir, &s)
	return uint64(s.Bavail) * uint64(s.Bsize), err
}
