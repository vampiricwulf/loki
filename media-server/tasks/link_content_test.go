package tasks

import (
	"context"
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
// got its number without the file being read again.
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
	if ea, eb := entryOf(t, db, a), entryOf(t, db, b); ea.content == 0 || ea.content != eb.content {
		t.Fatalf("a %+v, b %+v", ea, eb)
	}
	return a, b
}

// olderContent leaves the content of a file as a build left it that read a
// large file to the end only when another started the same way: without its
// whole-file hash. A library keeps such contents until its files are looked
// at again.
func olderContent(t *testing.T, db *sql.DB, path string) {
	t.Helper()
	if _, err := db.Exec(`UPDATE content SET whole = '' WHERE id = (SELECT content_id FROM media WHERE path = ?)`, path); err != nil {
		t.Fatal(err)
	}
}

// linkedTwiceOlder is linkedTwice as such a build left it.
func linkedTwiceOlder(t *testing.T, db *sql.DB, dir string, data []byte) (a, b string) {
	t.Helper()
	a, b = linkedTwice(t, db, dir, data)
	olderContent(t, db, a)
	return a, b
}

// linkedFiles are the linked files a test runs over: a small one, a large
// one, and a large one as an older build left it.
var linkedFiles = []struct {
	name   string
	size   int
	linked func(t *testing.T, db *sql.DB, dir string, data []byte) (a, b string)
}{
	{"small", 5000, linkedTwice},
	{"large", media.ContentHeadBytes + 4096, linkedTwice},
	{"large from an older build", media.ContentHeadBytes + 4096, linkedTwiceOlder},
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
	for _, c := range linkedFiles {
		t.Run(c.name, func(t *testing.T) {
			dir := needLinks(t)
			db := mediatest.NewLibrary(t, true)
			size := c.size
			data := fileBytes(1, size)
			a, b := c.linked(t, db, dir, data)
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
	for _, c := range linkedFiles[1:] {
		t.Run(c.name, func(t *testing.T) {
			dir := needLinks(t)
			db := mediatest.NewLibrary(t, true)
			size := c.size
			a, b := c.linked(t, db, dir, fileBytes(1, size))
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
		})
	}
}

// The link job writes nothing to the library. After it the entry of a name it
// replaced still describes the file that was there, so Ingest takes the name
// for a changed file. It is a name of the other file already.
func TestIngestLeavesANameTheLinkJobReplaced(t *testing.T) {
	for _, c := range linkedFiles {
		t.Run(c.name, func(t *testing.T) {
			dir := needLinks(t)
			db := mediatest.NewLibrary(t, true)
			data := fileBytes(1, c.size)
			a, b := c.linked(t, db, dir, data)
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

// stampAsSeen records a file as its entry's content, as if it had been
// looked at just now: what a build that took a file written again for
// unchanged by how it starts did, whatever the file ends with.
func stampAsSeen(t *testing.T, db *sql.DB, path string) {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := fileid.Of(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE media SET seen_size = ?, seen_mtime = ?, seen_file = ? WHERE path = ?`,
		st.Size(), st.ModTime().UnixMilli(), fileIDString(info.ID), path); err != nil {
		t.Fatal(err)
	}
}

// A content from an older build can have a file that ends otherwise: one that
// was written again and taken for unchanged by how it starts. A file written
// again is unchanged when it equals one of the content's files, and becomes a
// name of the very file it equals, not of any file of its content. The second
// file of a run is compared as the first was. The file that ends otherwise
// was read with the others, and has a content of its own from then on.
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
	olderContent(t, db, a)
	writtenAgain(t, first, other)
	stampAsSeen(t, db, first)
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
	if e0, ea := entryOf(t, db, first), entryOf(t, db, a); e0.content == ea.content || len(e0.whole) != 64 || len(ea.whole) != 64 || e0.whole == ea.whole {
		t.Errorf("0 %+v, a %+v", e0, ea)
	}
	if !strings.Contains(log, "1 entry") {
		t.Errorf("the log doesn't say that one file ends otherwise:\n%s", log)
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

// The number of a linked file's names covers only how the file starts. A file
// written at one of them is held against the other file of the content, which
// is all the library has of how it ended.
func TestIngestNoticesALargeFileWrittenAgainWithAnotherEnd(t *testing.T) {
	for _, c := range linkedFiles[1:] {
		t.Run(c.name, func(t *testing.T) {
			dir := needLinks(t)
			db := mediatest.NewLibrary(t, true)
			size := c.size
			a, b := c.linked(t, db, dir, fileBytes(1, size))
			results(t, db, b)
			was := entryOf(t, db, b)
			other := fileBytes(1, size)
			other[size-1]++
			writtenAgain(t, b, other)

			// Not asked to redo anything: it is counted and left.
			log, out := ingest(t, db, dir)
			if e := entryOf(t, db, b); e != was || resultsOf(t, db, b) != allResults {
				t.Errorf("not asked: %+v (was %+v), %+v", e, was, resultsOf(t, db, b))
			}
			if len(out) != 0 || !strings.Contains(log, "1 have other bytes") {
				t.Errorf("output %v\n%s", out, log)
			}

			log, out = ingest(t, db, dir, "--redo-changed")
			if e := entryOf(t, db, b); e.content == entryOf(t, db, a).content || e.seenSize != int64(size) || resultsOf(t, db, b) != ownResults {
				t.Errorf("asked: %+v, a %+v, %+v", e, entryOf(t, db, a), resultsOf(t, db, b))
			}
			if len(out) != 1 || out[0] != b || !strings.Contains(log, "1 changed") {
				t.Errorf("output %v\n%s", out, log)
			}
		})
	}
}

// The same bytes written again are the content's. The file is read to the end
// and held against the content's hash. For a content from an older build the
// other file is read too, and the content has its hash from then on.
func TestIngestKnowsALargeFileWrittenAgainWithTheSameBytes(t *testing.T) {
	for _, c := range linkedFiles[1:] {
		t.Run(c.name, func(t *testing.T) {
			dir := needLinks(t)
			db := mediatest.NewLibrary(t, true)
			data := fileBytes(1, c.size)
			a, b := c.linked(t, db, dir, data)
			older := entryOf(t, db, a).whole == ""
			results(t, db, b)
			date := writtenAgain(t, b, data)

			_, wholes := countReads(t)
			log, out := ingest(t, db, dir)
			ea, eb := entryOf(t, db, a), entryOf(t, db, b)
			if eb.content != ea.content || eb.seenMtime != date.UnixMilli() || len(eb.whole) != 64 || resultsOf(t, db, b) != allResults {
				t.Errorf("a %+v, b %+v, %+v", ea, eb, resultsOf(t, db, b))
			}
			if len(out) != 0 || strings.Contains(log, "other bytes") || sameFileOnDisk(t, a, b) {
				t.Errorf("output %v\n%s", out, log)
			}
			// b, and for the older content a.
			want := int64(1)
			if older {
				want = 2
			}
			if wholes.Load() != want {
				t.Errorf("%d whole reads, want %d", wholes.Load(), want)
			}
			heads, wholes := countReads(t)
			if ingest(t, db, dir); heads.Load()+wholes.Load() != 0 {
				t.Errorf("%d head and %d whole read(s) on the next run", heads.Load(), wholes.Load())
			}
		})
	}
}

// A large file that changed is read to the end once, to know that it ends as
// it did. A name of a linked file is not: an entry of the content names that
// very file, as after the link job, which leaves the entry of a name it
// replaced out of date. For a content from an older build the file is read
// once all the same, for the content's hash.
func TestIngestReadsAChangedLargeFileToTheEndOnce(t *testing.T) {
	size := media.ContentHeadBytes + 4096
	t.Run("a file with a new date", func(t *testing.T) {
		dir := t.TempDir()
		db := mediatest.NewLibrary(t, true)
		a := write(t, filepath.Join(dir, "a.mp4"), fileBytes(1, size))
		ingest(t, db, dir)
		later := time.Now().Add(time.Hour).Truncate(time.Second)
		if err := os.Chtimes(a, later, later); err != nil {
			t.Fatal(err)
		}
		heads, wholes := countReads(t)
		log, _ := ingest(t, db, dir)
		if e := entryOf(t, db, a); e.seenMtime != later.UnixMilli() || heads.Load() != 1 || wholes.Load() != 1 || strings.Contains(log, "other bytes") {
			t.Errorf("%+v after %d head and %d whole read(s)\n%s", e, heads.Load(), wholes.Load(), log)
		}
	})
	for _, c := range linkedFiles[1:] {
		t.Run("a name of a linked file, "+c.name, func(t *testing.T) {
			dir := needLinks(t)
			db := mediatest.NewLibrary(t, true)
			a, b := c.linked(t, db, dir, fileBytes(1, size))
			want := int64(0)
			if entryOf(t, db, a).whole == "" {
				want = 1
			}
			if _, err := db.Exec(`UPDATE media SET seen_mtime = seen_mtime + 5000, seen_file = '0:0' WHERE path = ?`, b); err != nil {
				t.Fatal(err)
			}
			heads, wholes := countReads(t)
			log, out := ingest(t, db, dir, "--link")
			ea, eb := entryOf(t, db, a), entryOf(t, db, b)
			if eb.seenFileID != ea.seenFileID || eb.seenMtime != ea.seenMtime || eb.content != ea.content || len(eb.whole) != 64 {
				t.Errorf("a %+v, b %+v", ea, eb)
			}
			if heads.Load() != 1 || wholes.Load() != want || len(out) != 0 || strings.Contains(log, "Linked") {
				t.Errorf("%d head and %d whole read(s), want %d, output %v\n%s", heads.Load(), wholes.Load(), want, out, log)
			}
		})
	}
}

// A file of a content from an older build that can't be read says nothing
// about the one that was written again, which then stays the content's. The
// content waits for its hash until all of its files can be read.
func TestIngestLeavesALargeFileWrittenAgainThatItCannotCompare(t *testing.T) {
	dir := needLinks(t)
	db := mediatest.NewLibrary(t, true)
	size := media.ContentHeadBytes + 4096
	a, b := linkedTwiceOlder(t, db, dir, fileBytes(1, size))
	other := fileBytes(1, size)
	other[size-1]++
	date := writtenAgain(t, b, other)
	old := readWhole
	readWhole = func(ctx context.Context, path string) (string, error) {
		if path == a {
			return "", os.ErrPermission
		}
		return old(ctx, path)
	}
	t.Cleanup(func() { readWhole = old })

	log, _ := ingest(t, db, dir, "--link")
	if e := entryOf(t, db, b); e.content != entryOf(t, db, a).content || e.seenMtime != date.UnixMilli() || e.whole != "" {
		t.Errorf("b %+v, a %+v", e, entryOf(t, db, a))
	}
	if strings.Contains(log, "other bytes") || strings.Contains(log, "Linked") || sameFileOnDisk(t, a, b) {
		t.Errorf("one file %v\n%s", sameFileOnDisk(t, a, b), log)
	}
}

// A new copy that starts as a content from an older build does has every file
// of that content read to the end. The one that ends otherwise gets a content
// of its own, and the copy becomes a name of a file it equals.
func TestANewLargeCopyTellsTheFilesOfAnOlderContentApart(t *testing.T) {
	dir := needLinks(t)
	db := mediatest.NewLibrary(t, true)
	size := media.ContentHeadBytes + 4096
	data := fileBytes(1, size)
	other := fileBytes(1, size)
	other[size-1]++
	a, _ := linkedTwice(t, db, dir, data)
	// Added after a, and before it by name.
	odd := filepath.Join(dir, "0.mp4")
	if err := os.Link(a, odd); err != nil {
		t.Fatal(err)
	}
	ingest(t, db, dir)
	olderContent(t, db, a)
	writtenAgain(t, odd, other)
	stampAsSeen(t, db, odd)
	if e := entryOf(t, db, odd); e.content != entryOf(t, db, a).content || e.whole != "" {
		t.Fatalf("the file that ends otherwise is recorded as %+v", e)
	}
	n := write(t, filepath.Join(dir, "n.mp4"), data)

	_, wholes := countReads(t)
	log, _ := ingest(t, db, dir, "--link")
	ea, e0, en := entryOf(t, db, a), entryOf(t, db, odd), entryOf(t, db, n)
	if e0.content == ea.content || en.content != ea.content || len(ea.whole) != 64 || len(e0.whole) != 64 || ea.whole == e0.whole {
		t.Errorf("a %+v, 0 %+v, n %+v", ea, e0, en)
	}
	// n, 0 and a, once each. The number stays with the first file by path,
	// which is 0 here: both names of the other file get the new one.
	if wholes.Load() != 3 || !strings.Contains(log, "2 entries") {
		t.Errorf("%d whole reads, want 3\n%s", wholes.Load(), log)
	}
	if !sameFileOnDisk(t, a, n) || sameFileOnDisk(t, odd, n) {
		t.Fatalf("a name of a %v, of 0 %v\n%s", sameFileOnDisk(t, a, n), sameFileOnDisk(t, odd, n), log)
	}
	if got, err := os.ReadFile(n); err != nil || len(got) != size || got[size-1] != data[size-1] {
		t.Errorf("n no longer holds its own bytes (%v)", err)
	}
}

// The link job keeps the file with the most names and gives it the oldest
// date of them all. A name it replaced that had that date looks as it did, by
// size and date, and its entry still has the id of the file that was there.
// It is a file of the content all the same, and what is written again at
// another name is linked to it.
func TestIngestLinksToANameTheLinkJobReplaced(t *testing.T) {
	for _, c := range linkedFiles {
		t.Run(c.name, func(t *testing.T) {
			dir := needLinks(t)
			db := mediatest.NewLibrary(t, true)
			data := fileBytes(1, c.size)
			a, b := c.linked(t, db, dir, data)
			old, _ := os.Stat(a)
			writtenAgain(t, b, data)
			ingest(t, db, dir)
			// The job: b's file stays, a becomes a name of it, with a's date.
			if err := os.Remove(a); err != nil {
				t.Fatal(err)
			}
			if err := os.Link(b, a); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(b, old.ModTime(), old.ModTime()); err != nil {
				t.Fatal(err)
			}
			if log, _ := ingest(t, db, dir, "--link"); strings.Contains(log, "Linked") {
				t.Fatalf("one file already:\n%s", log)
			}

			writtenAgain(t, b, data)
			log, _ := ingest(t, db, dir, "--link")
			if !sameFileOnDisk(t, a, b) || !strings.Contains(log, "Linked 1 file(s)") {
				t.Fatalf("b is still a file of its own\n%s", log)
			}
			if ea, eb := entryOf(t, db, a), entryOf(t, db, b); ea.seenFileID == "" || ea.seenFileID != eb.seenFileID || ea.content != eb.content {
				t.Errorf("a %+v, b %+v", ea, eb)
			}
			heads, wholes := countReads(t)
			log, out := ingest(t, db, dir, "--link")
			if heads.Load()+wholes.Load() != 0 || len(out) != 0 || strings.Contains(log, "Linked") {
				t.Errorf("%d head and %d whole read(s), output %v on the next run\n%s", heads.Load(), wholes.Load(), out, log)
			}
		})
	}
}

// Such a name is also a file the other files of a content from an older
// build are held against.
func TestIngestHoldsALargeFileAgainstANameTheLinkJobReplaced(t *testing.T) {
	dir := needLinks(t)
	db := mediatest.NewLibrary(t, true)
	size := media.ContentHeadBytes + 4096
	data := fileBytes(1, size)
	a, b := linkedTwiceOlder(t, db, dir, data)
	old, _ := os.Stat(a)
	// b was written again, and the job made a a name of that file before
	// Ingest saw any of it. Both look as they did, by size and date.
	for _, step := range []func() error{
		func() error { return os.Remove(b) },
		func() error { return os.WriteFile(b, data, 0o644) },
		func() error { return os.Remove(a) },
		func() error { return os.Link(b, a) },
		// Through each name: a folder lists a name with the date the file
		// had when it was last written or dated through that name.
		func() error { return os.Chtimes(b, old.ModTime(), old.ModTime()) },
		func() error { return os.Chtimes(a, old.ModTime(), old.ModTime()) },
	} {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
	was := entryOf(t, db, b)
	other := fileBytes(1, size)
	other[size-1]++
	writtenAgain(t, b, other)

	log, _ := ingest(t, db, dir, "--link")
	if e := entryOf(t, db, b); e != was || !strings.Contains(log, "1 have other bytes") || sameFileOnDisk(t, a, b) {
		t.Errorf("b %+v (was %+v), one file %v\n%s", e, was, sameFileOnDisk(t, a, b), log)
	}
}

// Another file at the path of an entry, with the size and date the entry
// saw, need not hold what the entry's file held: it is read first.
func TestIngestDoesNotLinkToAnotherFileWithTheSameSizeAndDate(t *testing.T) {
	dir := needLinks(t)
	db := mediatest.NewLibrary(t, true)
	a := write(t, filepath.Join(dir, "a.png"), fileBytes(1, 5000))
	ingest(t, db, dir)
	st, _ := os.Stat(a)
	if err := os.Remove(a); err != nil {
		t.Fatal(err)
	}
	// Kept open: the drive may give the new file the old one's id otherwise.
	hold := write(t, filepath.Join(dir, "hold.txt"), []byte("x"))
	write(t, a, fileBytes(7, 5000))
	if err := os.Chtimes(a, st.ModTime(), st.ModTime()); err != nil {
		t.Fatal(err)
	}
	if entryOf(t, db, a).seenFileID == fileIDOf(t, a) {
		t.Skipf("the new file got the old one's id (%s)", hold)
	}
	b := write(t, filepath.Join(dir, "b.png"), fileBytes(1, 5000))
	log, _ := ingest(t, db, dir, "--link")
	if sameFileOnDisk(t, a, b) || strings.Contains(log, "Linked") {
		t.Errorf("linked to a file with other bytes\n%s", log)
	}
	if got, err := os.ReadFile(b); err != nil || len(got) != 5000 || got[0] != 1 {
		t.Errorf("b no longer holds its own bytes (%v)", err)
	}
}

func fileIDOf(t *testing.T, path string) string {
	t.Helper()
	info, err := fileid.Of(path)
	if err != nil {
		t.Fatal(err)
	}
	return fileIDString(info.ID)
}

// A linked file that is changed in place, with the size and the start it
// had, is known by its end at each of its names: also at the one it was not
// written through, for which a folder on NTFS still lists the old date.
func TestIngestNoticesALinkedLargeFileChangedInPlace(t *testing.T) {
	mediatest.BothLayouts(t, linkedLargeFileChangedInPlace)
}

func linkedLargeFileChangedInPlace(t *testing.T, db *sql.DB) {
	dir := needLinks(t)
	size := media.ContentHeadBytes + 4096
	data := fileBytes(1, size)
	a, b := linkedTwice(t, db, dir, data)
	wasA, wasB := entryOf(t, db, a), entryOf(t, db, b)
	file, err := os.OpenFile(a, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteAt([]byte{data[size-1] + 1}, int64(size-1)); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Hour).Truncate(time.Second)
	if err := os.Chtimes(a, later, later); err != nil {
		t.Fatal(err)
	}

	log, out := ingest(t, db, dir, "--link")
	if !strings.Contains(log, "2 have other bytes") || len(out) != 0 || !sameFileOnDisk(t, a, b) {
		t.Errorf("output %v\n%s", out, log)
	}
	if ea, eb := entryOf(t, db, a), entryOf(t, db, b); ea != wasA || eb != wasB {
		t.Errorf("a %+v (was %+v), b %+v (was %+v)", ea, wasA, eb, wasB)
	}
}

// A name of a linked file is not moved to another copy of its content.
func TestIngestLeavesANameOfALinkedFileWithItsFile(t *testing.T) {
	dir := needLinks(t)
	db := mediatest.NewLibrary(t, true)
	data := fileBytes(1, media.ContentHeadBytes+4096)
	a, b := linkedTwice(t, db, dir, data)
	c := write(t, filepath.Join(dir, "c.mp4"), data)
	ingest(t, db, dir)
	if sameFileOnDisk(t, a, c) || entryOf(t, db, c).content != entryOf(t, db, a).content {
		t.Fatalf("c %+v, a %+v", entryOf(t, db, c), entryOf(t, db, a))
	}
	if _, err := db.Exec(`UPDATE media SET seen_mtime = seen_mtime + 5000, seen_file = '0:0' WHERE path = ?`, b); err != nil {
		t.Fatal(err)
	}
	log, _ := ingest(t, db, dir, "--link")
	if !sameFileOnDisk(t, a, b) || sameFileOnDisk(t, b, c) || strings.Contains(log, "freeing") {
		t.Errorf("a and b one file %v, b and c one file %v\n%s", sameFileOnDisk(t, a, b), sameFileOnDisk(t, b, c), log)
	}
}

// An entry vouches for a file only if it saw that very file. One whose path
// names the file now, as after the link job, did not: the file is read.
func TestIngestReadsALargeFileThatNoEntrySaw(t *testing.T) {
	dir := needLinks(t)
	db := mediatest.NewLibrary(t, true)
	a, b := linkedTwice(t, db, dir, fileBytes(1, media.ContentHeadBytes+4096))
	if _, err := db.Exec(`UPDATE media SET seen_file = '0:0' WHERE path = ?`, a); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE media SET seen_mtime = seen_mtime + 5000, seen_file = '0:1' WHERE path = ?`, b); err != nil {
		t.Fatal(err)
	}
	_, wholes := countReads(t)
	log, out := ingest(t, db, dir)
	if eb := entryOf(t, db, b); eb.content != entryOf(t, db, a).content || eb.seenFileID != fileIDOf(t, b) || wholes.Load() != 1 {
		t.Errorf("b %+v after %d whole read(s)", eb, wholes.Load())
	}
	if len(out) != 0 || strings.Contains(log, "other bytes") {
		t.Errorf("output %v\n%s", out, log)
	}
}
