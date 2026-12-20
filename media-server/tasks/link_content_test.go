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

func sameFileOnDisk(t *testing.T, a, b string) bool {
	t.Helper()
	x, err := fileid.Of(a)
	if err != nil {
		t.Fatal(err)
	}
	y, err := fileid.Of(b)
	if err != nil {
		t.Fatal(err)
	}
	return x.ID == y.ID
}

func needLinks(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if !fileid.CanLink(write(t, filepath.Join(dir, "probe.txt"), []byte("x"))) {
		t.Skip("no hard links here")
	}
	return dir
}

func TestIngestLinksANewCopyWhenAsked(t *testing.T) {
	dir := needLinks(t)
	db := mediatest.NewLibrary(t, true)
	a := write(t, filepath.Join(dir, "a.png"), fileBytes(1, 5000))
	big := write(t, filepath.Join(dir, "big.mp4"), fileBytes(2, media.ContentHeadBytes+4096))
	ingest(t, db, dir, "--link")
	b := write(t, filepath.Join(dir, "b.png"), fileBytes(1, 5000))
	big2 := write(t, filepath.Join(dir, "big2.mp4"), fileBytes(2, media.ContentHeadBytes+4096))
	// Starts as big does and ends otherwise.
	tail := fileBytes(2, media.ContentHeadBytes+4096)
	tail[len(tail)-1]++
	big3 := write(t, filepath.Join(dir, "big3.mp4"), tail)
	// An older copy: the file keeps the oldest date, as with the link job.
	old := time.Now().Add(-48 * time.Hour).Truncate(time.Second)
	if err := os.Chtimes(big2, old, old); err != nil {
		t.Fatal(err)
	}

	if _, err := ingestWith(t, db, dir); err != nil || sameFileOnDisk(t, a, b) {
		t.Fatalf("linked without being asked (%v)", err)
	}
	if err := os.Remove(b); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM media WHERE path IN (?, ?, ?)`, b, big2, big3); err != nil {
		t.Fatal(err)
	}
	write(t, b, fileBytes(1, 5000))

	log, _ := ingest(t, db, dir, "--link")
	if !sameFileOnDisk(t, a, b) || !sameFileOnDisk(t, big, big2) || sameFileOnDisk(t, big, big3) {
		t.Fatalf("a=b %v, big=big2 %v, big=big3 %v\n%s", sameFileOnDisk(t, a, b), sameFileOnDisk(t, big, big2), sameFileOnDisk(t, big, big3), log)
	}
	if !strings.Contains(log, "Linked 2 file(s)") {
		t.Errorf("the log doesn't say so:\n%s", log)
	}
	if st, _ := os.Stat(big); !st.ModTime().Equal(old) {
		t.Errorf("the linked file's date is %v, want the older copy's %v", st.ModTime(), old)
	}
	if data, err := os.ReadFile(b); err != nil || len(data) != 5000 {
		t.Errorf("b reads %d bytes (%v)", len(data), err)
	}
	// The library knows how the files look now: nothing is read next time.
	heads, _ := countReads(t)
	log, out := ingest(t, db, dir, "--link")
	if heads.Load() != 0 || len(out) != 0 {
		t.Errorf("%d read(s) and output %v on the next run\n%s", heads.Load(), out, log)
	}
	for _, p := range []string{a, b, big, big2} {
		if e := entryOf(t, db, p); e.seenFileID == "" || e.content == 0 {
			t.Errorf("%s is recorded as %+v", filepath.Base(p), e)
		}
	}
}

// A copy is only linked to a file that is still what the library saw.
func TestIngestDoesNotLinkToAFileThatChanged(t *testing.T) {
	dir := needLinks(t)
	db := mediatest.NewLibrary(t, true)
	a := write(t, filepath.Join(dir, "a.png"), fileBytes(1, 5000))
	ingest(t, db, dir)
	// Other bytes, and the library isn't told: only this folder is ingested.
	write(t, a, fileBytes(7, 5000))
	sub := filepath.Join(dir, "sub")
	b := write(t, filepath.Join(sub, "b.png"), fileBytes(1, 5000))
	ingest(t, db, sub, "--link")
	if sameFileOnDisk(t, a, b) {
		t.Error("linked to a file with other bytes")
	}
}

func TestHashStepLinksCopiesWhenAsked(t *testing.T) {
	dir := needLinks(t)
	db := mediatest.NewLibrary(t, true)
	a := libraryFile(t, db, filepath.Join(dir, "a.png"), fileBytes(1, 5000))
	b := libraryFile(t, db, filepath.Join(dir, "b.png"), fileBytes(1, 5000))
	c := libraryFile(t, db, filepath.Join(dir, "c.png"), fileBytes(2, 5000))
	log := runOps(t, db, "hash", []string{"--hash-link", "--workers=1"}, a, b, c)
	if !sameFileOnDisk(t, a, b) || sameFileOnDisk(t, a, c) {
		t.Errorf("a=b %v, a=c %v\n%s", sameFileOnDisk(t, a, b), sameFileOnDisk(t, a, c), log)
	}
	if !strings.Contains(log, "Linked 1 file(s)") {
		t.Errorf("the log doesn't say so:\n%s", log)
	}
}

// Copies that were hashed before content numbers get their number while the
// first of them is looked at, and are linked all the same.
func TestHashStepLinksCopiesThatWereHashedBefore(t *testing.T) {
	for name, size := range map[string]int{"small": 5000, "large": media.ContentHeadBytes + 4096} {
		t.Run(name, func(t *testing.T) {
			dir := needLinks(t)
			db := mediatest.NewLibrary(t, true)
			var copies []string
			for _, n := range []string{"a.mp4", "b.mp4", "c.mp4", "d.mp4"} {
				copies = append(copies, hashedBefore(t, db, filepath.Join(dir, n), fileBytes(1, size)))
			}
			log := runOps(t, db, "hash", []string{"--hash-link", "--workers=2"}, copies...)
			for _, p := range copies[1:] {
				if !sameFileOnDisk(t, copies[0], p) {
					t.Errorf("%s is not linked to %s", filepath.Base(p), filepath.Base(copies[0]))
				}
			}
			if !strings.Contains(log, "Linked 3 file(s)") {
				t.Errorf("the log doesn't say three were linked:\n%s", log)
			}
		})
	}
}

// linkedTwice is a file with two names that Ingest has seen: the second name
// got its number without the file being read to the end.
func linkedTwice(t *testing.T, db *sql.DB, dir string, data []byte) (a, b string) {
	t.Helper()
	a = write(t, filepath.Join(dir, "a.mp4"), data)
	b = filepath.Join(dir, "b.mp4")
	if err := os.Link(a, b); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-48 * time.Hour).Truncate(time.Second)
	if err := os.Chtimes(a, old, old); err != nil {
		t.Fatal(err)
	}
	ingest(t, db, dir, "--link")
	if ea, eb := entryOf(t, db, a), entryOf(t, db, b); ea.content == 0 || ea.content != eb.content || ea.whole != "" {
		t.Fatalf("a %+v, b %+v", ea, eb)
	}
	return a, b
}

// writtenAgain puts a file of its own at a name of a linked file, as a
// program does that fetches the file anew, with the date it gives it.
func writtenAgain(t *testing.T, path string, data []byte) time.Time {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	write(t, path, data)
	date := time.Now().Add(-24 * time.Hour).Truncate(time.Second)
	if err := os.Chtimes(path, date, date); err != nil {
		t.Fatal(err)
	}
	return date
}

// The entry is not new, so this is no new copy: the file is one that changed
// and holds what it held.
func TestIngestLinksACopyThatWasWrittenAgain(t *testing.T) {
	for name, size := range map[string]int{"small": 5000, "large": media.ContentHeadBytes + 4096} {
		t.Run(name, func(t *testing.T) {
			dir := needLinks(t)
			db := mediatest.NewLibrary(t, true)
			data := fileBytes(1, size)
			a, b := linkedTwice(t, db, dir, data)
			old, _ := os.Stat(a)
			writtenAgain(t, b, data)

			log, out := ingest(t, db, dir, "--link")
			if !sameFileOnDisk(t, a, b) {
				t.Fatalf("b is still a file of its own\n%s", log)
			}
			if !strings.Contains(log, "Linked 1 file(s)") || len(out) != 0 {
				t.Errorf("output %v, log:\n%s", out, log)
			}
			if st, _ := os.Stat(b); !st.ModTime().Equal(old.ModTime()) {
				t.Errorf("the file's date is %v, want the older one %v", st.ModTime(), old.ModTime())
			}
			if got, err := os.ReadFile(b); err != nil || len(got) != size {
				t.Errorf("b reads %d bytes (%v)", len(got), err)
			}
			if e := entryOf(t, db, a); size > media.ContentHeadBytes && len(e.whole) != 64 {
				t.Errorf("both were read to the end, and the content has whole %q", e.whole)
			}
			heads, wholes := countReads(t)
			log, out = ingest(t, db, dir, "--link")
			if heads.Load()+wholes.Load() != 0 || len(out) != 0 || strings.Contains(log, "Linked") {
				t.Errorf("%d head and %d whole read(s), output %v on the next run\n%s", heads.Load(), wholes.Load(), out, log)
			}
		})
	}
}

func TestIngestLinksNothingWrittenAgainUnlessAsked(t *testing.T) {
	dir := needLinks(t)
	db := mediatest.NewLibrary(t, true)
	data := fileBytes(1, 5000)
	a, b := linkedTwice(t, db, dir, data)
	writtenAgain(t, b, data)
	if log, _ := ingest(t, db, dir); sameFileOnDisk(t, a, b) || strings.Contains(log, "Linked") {
		t.Errorf("linked without being asked\n%s", log)
	}
}

// The number of a linked file's names covers only how the file starts. What
// was written at one of them may end otherwise, and is then no copy.
func TestIngestDoesNotLinkAFileWrittenAgainWithAnotherEnd(t *testing.T) {
	dir := needLinks(t)
	db := mediatest.NewLibrary(t, true)
	size := media.ContentHeadBytes + 4096
	a, b := linkedTwice(t, db, dir, fileBytes(1, size))
	other := fileBytes(1, size)
	other[size-1]++
	writtenAgain(t, b, other)

	log, _ := ingest(t, db, dir, "--link")
	if sameFileOnDisk(t, a, b) || strings.Contains(log, "Linked") {
		t.Fatalf("linked to a file that ends otherwise\n%s", log)
	}
	if got, err := os.ReadFile(b); err != nil || len(got) != size || got[size-1] != other[size-1] {
		t.Errorf("b no longer holds its own bytes (%v)", err)
	}
	if got, err := os.ReadFile(a); err != nil || len(got) != size || got[size-1] == other[size-1] {
		t.Errorf("a no longer holds its own bytes (%v)", err)
	}
}

// The link job writes nothing to the library. After it the entry of a name it
// replaced still describes the file that was there, so Ingest takes the name
// for a changed file. It is a name of the other file already.
func TestIngestLeavesANameTheLinkJobReplaced(t *testing.T) {
	for name, size := range map[string]int{"small": 5000, "large": media.ContentHeadBytes + 4096} {
		t.Run(name, func(t *testing.T) {
			dir := needLinks(t)
			db := mediatest.NewLibrary(t, true)
			data := fileBytes(1, size)
			a, b := linkedTwice(t, db, dir, data)
			writtenAgain(t, b, data)
			ingest(t, db, dir)
			if err := os.Remove(b); err != nil {
				t.Fatal(err)
			}
			if err := os.Link(a, b); err != nil {
				t.Fatal(err)
			}

			log, out := ingest(t, db, dir, "--link")
			if !sameFileOnDisk(t, a, b) || strings.Contains(log, "Linked") || len(out) != 0 {
				t.Errorf("one file %v, output %v, log:\n%s", sameFileOnDisk(t, a, b), out, log)
			}
			if ea, eb := entryOf(t, db, a), entryOf(t, db, b); eb.seenFileID == "" || eb.seenFileID != ea.seenFileID || eb.content != ea.content {
				t.Errorf("a %+v, b %+v", ea, eb)
			}
			heads, wholes := countReads(t)
			log, out = ingest(t, db, dir, "--link")
			if heads.Load()+wholes.Load() != 0 || len(out) != 0 || strings.Contains(log, "Linked") {
				t.Errorf("%d head and %d whole read(s), output %v on the next run\n%s", heads.Load(), wholes.Load(), out, log)
			}
		})
	}
}

// A content can have a file that ends otherwise: one that was written again
// before, and taken for unchanged by how it starts. A file is compared with
// the very file it becomes a name of, not with any file of its content, and
// the second file of a run is compared as the first was.
func TestIngestLinksAFileWrittenAgainToTheFileItEquals(t *testing.T) {
	dir := needLinks(t)
	db := mediatest.NewLibrary(t, true)
	size := media.ContentHeadBytes + 4096
	data := fileBytes(1, size)
	other := fileBytes(1, size)
	other[size-1]++
	a := write(t, filepath.Join(dir, "a.mp4"), data)
	first, c, e := filepath.Join(dir, "0.mp4"), filepath.Join(dir, "c.mp4"), filepath.Join(dir, "e.mp4")
	for _, name := range []string{first, c, e} {
		if err := os.Link(a, name); err != nil {
			t.Fatal(err)
		}
	}
	ingest(t, db, dir, "--link")
	writtenAgain(t, first, other)
	ingest(t, db, dir)
	if e := entryOf(t, db, first); e.content != entryOf(t, db, a).content || e.whole != "" {
		t.Fatalf("the file that ends otherwise is recorded as %+v", e)
	}
	writtenAgain(t, c, data)
	writtenAgain(t, e, data)

	_, wholes := countReads(t)
	log, _ := ingest(t, db, dir, "--link")
	for _, p := range []string{c, e} {
		if !sameFileOnDisk(t, a, p) || sameFileOnDisk(t, first, p) {
			t.Errorf("%s: a name of a %v, of 0 %v", filepath.Base(p), sameFileOnDisk(t, a, p), sameFileOnDisk(t, first, p))
		}
	}
	if !strings.Contains(log, "Linked 2 file(s)") {
		t.Errorf("the log doesn't say two were linked:\n%s", log)
	}
	// c and e, and each file they were compared with once: 0 and a.
	if wholes.Load() != 4 {
		t.Errorf("%d whole reads, want 4", wholes.Load())
	}
	for path, last := range map[string]byte{a: data[size-1], c: data[size-1], e: data[size-1], first: other[size-1]} {
		if got, err := os.ReadFile(path); err != nil || len(got) != size || got[size-1] != last {
			t.Errorf("%s no longer holds its own bytes (%v)", filepath.Base(path), err)
		}
	}
}

// mixedContent is a content with its whole-file hash that holds two files with
// those bytes, a.mp4 and b.mp4, and 0.mp4, which ends otherwise: what a build
// that took a file written again for unchanged by how it starts could leave.
// add puts the files into the library.
func mixedContent(t *testing.T, db *sql.DB, dir string, data []byte, add func(paths ...string)) (a, odd string) {
	t.Helper()
	other := append([]byte(nil), data...)
	other[len(other)-1]++
	a = write(t, filepath.Join(dir, "a.mp4"), data)
	b := write(t, filepath.Join(dir, "b.mp4"), data)
	odd = write(t, filepath.Join(dir, "0.mp4"), other)
	add(a, b, odd)
	ea := entryOf(t, db, a)
	if len(ea.whole) != 64 || entryOf(t, db, b).content != ea.content || entryOf(t, db, odd).content == ea.content {
		t.Fatalf("a %+v, b %+v, 0 %+v", ea, entryOf(t, db, b), entryOf(t, db, odd))
	}
	if _, err := db.Exec(`UPDATE media SET content_id = ? WHERE path = ?`, ea.content, odd); err != nil {
		t.Fatal(err)
	}
	return a, odd
}

// The content's whole-file hash says what a new copy holds, and not what
// every file of the content holds: the copy is read through together with the
// very file it becomes a name of.
func TestANewLargeCopyIsLinkedToTheFileItEquals(t *testing.T) {
	size := media.ContentHeadBytes + 4096
	data := fileBytes(1, size)
	check := func(t *testing.T, a, odd, n, log string, wholes int64) {
		t.Helper()
		if !sameFileOnDisk(t, a, n) || sameFileOnDisk(t, odd, n) {
			t.Fatalf("a name of a %v, of 0 %v\n%s", sameFileOnDisk(t, a, n), sameFileOnDisk(t, odd, n), log)
		}
		if !strings.Contains(log, "Linked 1 file(s)") {
			t.Errorf("the log doesn't say so:\n%s", log)
		}
		for path, last := range map[string]byte{a: data[size-1], n: data[size-1], odd: data[size-1] + 1} {
			if got, err := os.ReadFile(path); err != nil || len(got) != size || got[size-1] != last {
				t.Errorf("%s no longer holds its own bytes (%v)", filepath.Base(path), err)
			}
		}
		// The copy, and each file it was compared with: 0 and a.
		if wholes != 3 {
			t.Errorf("%d whole reads, want 3", wholes)
		}
	}
	t.Run("ingest", func(t *testing.T) {
		dir := needLinks(t)
		db := mediatest.NewLibrary(t, true)
		a, odd := mixedContent(t, db, dir, data, func(...string) { ingest(t, db, dir) })
		n := write(t, filepath.Join(dir, "n.mp4"), data)
		_, wholes := countReads(t)
		log, _ := ingest(t, db, dir, "--link")
		check(t, a, odd, n, log, wholes.Load())
	})
	t.Run("hash step", func(t *testing.T) {
		dir := needLinks(t)
		db := mediatest.NewLibrary(t, true)
		a, odd := mixedContent(t, db, dir, data, func(paths ...string) {
			for _, p := range paths {
				st, err := os.Stat(p)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := db.Exec(`INSERT INTO media (path, size, mtime) VALUES (?, ?, ?)`, p, st.Size(), st.ModTime().UnixMilli()); err != nil {
					t.Fatal(err)
				}
			}
			runOps(t, db, "hash", []string{"--workers=1"}, paths...)
		})
		n := libraryFile(t, db, filepath.Join(dir, "n.mp4"), data)
		_, wholes := countReads(t)
		log := runOps(t, db, "hash", []string{"--hash-link", "--workers=1"}, n)
		check(t, a, odd, n, log, wholes.Load())
	})
}
