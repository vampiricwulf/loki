package fileid

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// Of looks up a file. It opens it without asking to read it, which also works
// while another program has it open.
func Of(path string) (Info, error) {
	p, err := windows.UTF16PtrFromString(longPath(path))
	if err != nil {
		return Info{}, err
	}
	h, err := windows.CreateFile(p, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return Info{}, &os.PathError{Op: "open", Path: path, Err: err}
	}
	defer windows.CloseHandle(h)
	var d windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &d); err != nil {
		return Info{}, &os.PathError{Op: "stat", Path: path, Err: err}
	}
	return Info{
		ID:    ID{Volume: uint64(d.VolumeSerialNumber), File: uint64(d.FileIndexHigh)<<32 | uint64(d.FileIndexLow)},
		Links: int(d.NumberOfLinks),
	}, nil
}

// longPath lets a path past 260 characters through, as package os does.
func longPath(path string) string {
	if len(path) < 248 || len(path) > 1 && path[:2] == `\\` {
		return path
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	return `\\?\` + abs
}

const supportsHardLinks = 0x00400000 // FILE_SUPPORTS_HARD_LINKS

// CanLink tells whether the drive a file is on has hard links; exFAT has not.
func CanLink(path string) bool {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	root := make([]uint16, 1024)
	if err := windows.GetVolumePathName(p, &root[0], uint32(len(root))); err != nil {
		return false
	}
	var flags uint32
	if err := windows.GetVolumeInformation(&root[0], nil, 0, nil, nil, &flags, nil, 0); err != nil {
		return false
	}
	return flags&supportsHardLinks != 0
}

// IsTooMany tells whether a link failed because the file has as many names as
// the drive allows (1,024 on NTFS).
func IsTooMany(err error) bool { return errors.Is(err, windows.ERROR_TOO_MANY_LINKS) }
