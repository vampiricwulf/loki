//go:build !windows

package fileid

import (
	"errors"
	"os"
	"syscall"
)

// Of looks up a file.
func Of(path string) (Info, error) {
	st, err := os.Stat(path)
	if err != nil {
		return Info{}, err
	}
	s, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return Info{}, &os.PathError{Op: "stat", Path: path, Err: errors.ErrUnsupported}
	}
	return Info{ID: ID{Volume: uint64(s.Dev), File: uint64(s.Ino)}, Links: int(s.Nlink)}, nil
}

// CanLink tells whether a file's drive has hard links. It isn't known here
// before trying.
func CanLink(string) bool { return true }

// IsTooMany tells whether a link failed because the file has as many names as
// the drive allows.
func IsTooMany(err error) bool { return errors.Is(err, syscall.EMLINK) }
