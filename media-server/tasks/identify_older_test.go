package tasks

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stevecastle/shrike/fileid"
	"github.com/stevecastle/shrike/media"
	"github.com/stevecastle/shrike/media/mediatest"
)

// hashedBefore adds a file as a build before content numbers left it: with
// its hash and size, and no number.
func hashedBefore(t *testing.T, db *sql.DB, path string, data []byte) string {
	t.Helper()
	libraryFile(t, db, path, data)
	head, err := readHead(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE media SET hash = ?, size = ? WHERE path = ?`, head, len(data), path); err != nil {
		t.Fatal(err)
	}
	return path
}

// The library a first run meets: every file hashed, none numbered, and the
// copies among them with the same stored hash and size.
func TestHashStepNumbersCopiesThatWereHashedBefore(t *testing.T) {
	for name, size := range map[string]int{"small": 5000, "large": media.ContentHeadBytes + 4096} {
		t.Run(name, func(t *testing.T) {
			mediatest.BothLayouts(t, func(t *testing.T, db *sql.DB) {
				dir := t.TempDir()
				var same []string
				for _, n := range []string{"a.png", "b.png", "c.png"} {
					same = append(same, hashedBefore(t, db, filepath.Join(dir, n), fileBytes(1, size)))
				}
				other := hashedBefore(t, db, filepath.Join(dir, "other.png"), fileBytes(2, size))
				// Starts as the copies do, and ends otherwise.
				tail := fileBytes(1, size)
				tail[size-1]++
				ends := hashedBefore(t, db, filepath.Join(dir, "ends.png"), tail)

				log := runOps(t, db, "hash", []string{"--workers=4"}, append(same, other, ends)...)
				// Whichever entry the run reaches first has the others like
				// it numbered along the way, and those count too.
				if want := "Contents: 3 new, 2 a copy of another entry, 0 another name"; !strings.Contains(log, want) {
					t.Errorf("the log does not say %q:\n%s", want, log)
				}
				first := entryOf(t, db, same[0]).content
				for _, p := range same {
					if got := entryOf(t, db, p).content; got == 0 || got != first {
						t.Errorf("%s has content %d, the first copy %d", filepath.Base(p), got, first)
					}
				}
				if o, e := entryOf(t, db, other).content, entryOf(t, db, ends).content; o == 0 || e == 0 || o == first || e == first || o == e {
					t.Errorf("content numbers: copies %d, other %d, the one that ends otherwise %d", first, o, e)
				}
			})
		})
	}
}

// A large file with several names is read to the end once.
func TestHashStepReadsALinkedFileOnce(t *testing.T) {
	dir := t.TempDir()
	db := mediatest.NewLibrary(t, true)
	a := hashedBefore(t, db, filepath.Join(dir, "a.mp4"), fileBytes(1, media.ContentHeadBytes+4096))
	b := filepath.Join(dir, "b.mp4")
	if !fileid.CanLink(a) || os.Link(a, b) != nil {
		t.Skip("no hard links here")
	}
	if _, err := db.Exec(`INSERT INTO media (path, hash, size) SELECT ?, hash, size FROM media WHERE path = ?`, b, a); err != nil {
		t.Fatal(err)
	}
	_, wholes := countReads(t)
	runOps(t, db, "hash", []string{"--workers=1"}, a, b)
	if ea, eb := entryOf(t, db, a), entryOf(t, db, b); ea.content == 0 || ea.content != eb.content {
		t.Errorf("content a %d, b %d", ea.content, eb.content)
	}
	if wholes.Load() != 1 || len(entryOf(t, db, b).whole) != 64 {
		t.Errorf("the file was read to the end %d time(s)", wholes.Load())
	}
}

// A first run says what it found: of a file, a copy of it and a second name
// of it, one content is new, one entry is a copy and one another name,
// whichever of them the run reaches first.
func TestHashStepCountsLinkedNamesHashedBefore(t *testing.T) {
	for _, order := range [][]string{{"a.png", "copy.png", "name.png"}, {"name.png", "a.png", "copy.png"}, {"copy.png", "name.png", "a.png"}} {
		dir := t.TempDir()
		db := mediatest.NewLibrary(t, true)
		a := hashedBefore(t, db, filepath.Join(dir, "a.png"), fileBytes(1, 5000))
		hashedBefore(t, db, filepath.Join(dir, "copy.png"), fileBytes(1, 5000))
		name := filepath.Join(dir, "name.png")
		if !fileid.CanLink(a) || os.Link(a, name) != nil {
			t.Skip("no hard links here")
		}
		if _, err := db.Exec(`INSERT INTO media (path, hash, size) SELECT ?, hash, size FROM media WHERE path = ?`, name, a); err != nil {
			t.Fatal(err)
		}
		var paths []string
		for _, n := range order {
			paths = append(paths, filepath.Join(dir, n))
		}
		log := runOps(t, db, "hash", []string{"--workers=1"}, paths...)
		if want := "Contents: 1 new, 1 a copy of another entry, 1 another name"; !strings.Contains(log, want) {
			t.Errorf("starting with %s the log does not say %q:\n%s", order[0], want, log)
		}
	}
}

// An entry that has its hash was skipped by the Hash step before content
// numbers, whether or not its file could be read. One that can't be read now
// still is: it gets its number in a later run.
func TestHashStepSkipsAnOlderEntryThatCannotBeRead(t *testing.T) {
	db := mediatest.NewLibrary(t, true)
	dir := t.TempDir()
	held := hashedBefore(t, db, filepath.Join(dir, "held.png"), fileBytes(1, 5000))
	here := hashedBefore(t, db, filepath.Join(dir, "here.png"), fileBytes(2, 5000))
	read := readHead
	readHead = func(path string) (string, error) {
		if path == held {
			return "", errors.New("the file is in use")
		}
		return read(path)
	}
	t.Cleanup(func() { readHead = read })
	log := runOps(t, db, "hash", nil, held, here)
	if !strings.Contains(log, "1 skipped, 0 failed") {
		t.Errorf("the file that can't be read was not skipped:\n%s", log)
	}
	if e := entryOf(t, db, held); e.content != 0 || e.hash == "" {
		t.Errorf("its entry: %+v", e)
	}
	if entryOf(t, db, here).content == 0 {
		t.Error("the other file got no number")
	}
	// Asked to do it over, the run says the file can't be read.
	if log := runOps(t, db, "hash", []string{"--overwrite"}, held); !strings.Contains(log, "1 failed") {
		t.Errorf("with Overwrite:\n%s", log)
	}
}
