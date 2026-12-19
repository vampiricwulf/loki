// Package fileid tells which names on disk are the same file. Hard links are
// several names of one file: writing to one in place changes what all show.
package fileid

// ID is one file's identity on this computer.
type ID struct {
	Volume uint64
	File   uint64
}

// Info is what Of finds out about a name.
type Info struct {
	ID    ID
	Links int // how many names the file has
}
