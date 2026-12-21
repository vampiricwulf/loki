package tasks

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stevecastle/shrike/fileid"
	"github.com/stevecastle/shrike/media"
	"github.com/stevecastle/shrike/media/mediatest"
)

// gifBytes is n bytes that start as a GIF does, with a color table and the
// mark gif_optimizer leaves if marked.
func gifBytes(seed byte, n int, marked bool) []byte {
	b := append([]byte("GIF89a"), 1, 0, 1, 0, 0x81, 0, 0)
	b = append(b, make([]byte, 3*4)...)
	if marked {
		b = append(b, 0x21, 0xFF, 11)
		b = append(b, "GIFOPTIM1.0"...)
		b = append(b, 1, 'L', 0)
	}
	return append(b, fileBytes(seed, n-len(b))...)
}

// replaceFile writes a file again as gif_optimizer does: a new file under the
// old name, with the old date.
func replaceFile(t *testing.T, path string, data []byte) {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	tmp := write(t, path+".optimizing", data)
	if err := os.Chtimes(tmp, time.Time{}, st.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
}

func linkCount(t *testing.T, path string) int {
	t.Helper()
	info, err := fileid.Of(path)
	if err != nil {
		t.Fatal(err)
	}
	return int(info.Links)
}

func TestIngestKeepsTheResultsOfAnOptimizedGIFAndLinksItsNamesAgain(t *testing.T) {
	mediatest.BothLayouts(t, func(t *testing.T, db *sql.DB) {
		dir := t.TempDir()
		original := gifBytes(1, 9000, false)
		a := write(t, filepath.Join(dir, "a.gif"), original)
		b := filepath.Join(dir, "b.gif")
		if err := os.Link(a, b); err != nil {
			t.Fatal(err)
		}
		ingest(t, db, dir, "--link")
		results(t, db, a)
		want, was := resultsOf(t, db, a), entryOf(t, db, a)

		// The optimizer writes each name of the file on its own.
		for _, p := range []string{a, b} {
			replaceFile(t, p, gifBytes(1, 6000, true))
		}
		log, out := ingest(t, db, dir, "--link", "--redo-changed")
		now := entryOf(t, db, a)
		if now.content == was.content || now.hash == was.hash || now.size != 6000 || entryOf(t, db, b).content != now.content {
			t.Errorf("a is %+v, b %+v, a was %+v", now, entryOf(t, db, b), was)
		}
		if got := resultsOf(t, db, a); got != want {
			t.Errorf("a has %+v, want what it had, %+v", got, want)
		}
		if linkCount(t, a) != 2 {
			t.Errorf("a has %d names, want 2", linkCount(t, a))
		}
		if len(out) != 0 || !strings.Contains(log, "2 GIF(s) were optimized") {
			t.Errorf("output %v, log:\n%s", out, log)
		}
		key := media.ContentKey{Size: 9000, Head: was.hash}
		if content, _, found, err := media.OptimizedContent(db, key); err != nil || !found || content != now.content {
			t.Errorf("the bytes it had: content %d, found %v (%v)", content, found, err)
		}
	})
}

// The mark says the optimizer wrote the file, and the date that it did so to
// the file the library saw. Anything else is a file that was changed.
func TestOnlyAFileTheOptimizerWroteInPlaceCountsAsOptimized(t *testing.T) {
	for name, c := range map[string]struct {
		data []byte
		date time.Duration
	}{
		"no mark":      {gifBytes(1, 6000, false), 0},
		"another date": {gifBytes(1, 6000, true), time.Hour},
		"larger":       {gifBytes(1, 9500, true), 0},
	} {
		t.Run(name, func(t *testing.T) {
			db := mediatest.NewLibrary(t, false)
			id := newIdentifier(db)
			a := libraryFile(t, db, filepath.Join(t.TempDir(), "a.gif"), gifBytes(1, 9000, false))
			identifyFile(t, id, a, false, stalePolicy{})
			replaceFile(t, a, c.data)
			if c.date != 0 {
				if err := os.Chtimes(a, time.Time{}, time.Now().Add(c.date)); err != nil {
					t.Fatal(err)
				}
			}
			if got := identifyFile(t, id, a, false, stalePolicy{}); got != identStale {
				t.Errorf("outcome %d, want it left as changed", got)
			}
		})
	}
}
