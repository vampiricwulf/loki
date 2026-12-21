package tasks

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/stevecastle/shrike/media"
)

// gifMark is what gif_optimizer puts into every GIF it writes: an application
// extension right after the header and the global color table. The mode and
// the end of the block follow it.
var gifMark = append([]byte{0x21, 0xFF, 11}, "GIFOPTIM1.0"...)

func isGIF(path string) bool { return strings.EqualFold(filepath.Ext(path), ".gif") }

// hasGIFMark tells whether gif_optimizer wrote the file.
func hasGIFMark(path string) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	// The header, the largest color table and the mark.
	buf := make([]byte, 13+3*256+len(gifMark))
	n, err := io.ReadFull(file, buf)
	if err != nil && err != io.ErrUnexpectedEOF {
		return false
	}
	buf = buf[:n]
	if len(buf) < 13 || !bytes.HasPrefix(buf, []byte("GIF8")) {
		return false
	}
	at := 13
	if flags := buf[10]; flags&0x80 != 0 {
		at += 3 << (flags&7 + 1)
	}
	return len(buf) >= at && bytes.HasPrefix(buf[at:], gifMark)
}

// optimizedInPlace tells whether the file of an entry was written again by
// gif_optimizer since it was seen. It leaves its mark and keeps the date, and
// only writes a file that got smaller, or one it repaired: that one may have
// lost a frame, and is taken for changed unless it is smaller too.
func optimizedInPlace(f *seenFile, e entryRow) bool {
	return e.content != 0 && isGIF(f.path) && f.mtimeMs == e.seenMtime && f.size < e.seenSize && hasGIFMark(f.path)
}

// key is what tells the file's content from another. f must be read.
func (f *seenFile) key() media.ContentKey {
	key := media.ContentKey{Size: f.size, Head: f.head}
	if f.size > media.ContentHeadBytes {
		key.Whole = f.whole
	}
	return key
}
