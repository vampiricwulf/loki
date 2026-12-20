package tasks

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stevecastle/shrike/fileid"
	"github.com/stevecastle/shrike/media"
	"github.com/stevecastle/shrike/media/mediatest"
)

// fileBytes is n bytes that differ from seed to seed, from the first one on.
func fileBytes(seed byte, n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = seed + byte(i%251)
	}
	return b
}

// libraryFile writes a file and adds it to the library as Ingest does.
func libraryFile(t *testing.T, db *sql.DB, path string, data []byte) string {
	t.Helper()
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO media (path, size, mtime) VALUES (?, ?, ?)`, path, st.Size(), st.ModTime().UnixMilli()); err != nil {
		t.Fatal(err)
	}
	return path
}

func identifyFile(t *testing.T, id *identifier, path string, force bool, policy stalePolicy) identifyOutcome {
	t.Helper()
	f, err := seeFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := id.prepare(context.Background(), f, force); err != nil {
		t.Fatal(err)
	}
	out, err := id.settle(context.Background(), f, force, policy)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

type entryState struct {
	content           int64
	hash              string
	size, seenSize    int64
	seenMtime         int64
	whole, seenFileID string
}

func entryOf(t *testing.T, db *sql.DB, path string) entryState {
	t.Helper()
	var e entryState
	if err := db.QueryRow(`SELECT COALESCE(m.content_id, 0), COALESCE(m.hash, ''), COALESCE(m.size, 0), COALESCE(m.seen_size, 0),
		COALESCE(m.seen_mtime, 0), COALESCE(c.whole, ''), COALESCE(m.seen_file, '')
		FROM media m LEFT JOIN content c ON c.id = m.content_id WHERE m.path = ?`, path).
		Scan(&e.content, &e.hash, &e.size, &e.seenSize, &e.seenMtime, &e.whole, &e.seenFileID); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return e
}

// countReads counts the files read while the test runs: heads and whole files.
func countReads(t *testing.T) (heads, wholes *atomic.Int64) {
	t.Helper()
	heads, wholes = &atomic.Int64{}, &atomic.Int64{}
	oldHead, oldWhole := readHead, readWhole
	readHead = func(path string) (string, error) { heads.Add(1); return oldHead(path) }
	readWhole = func(ctx context.Context, path string) (string, error) { wholes.Add(1); return oldWhole(ctx, path) }
	t.Cleanup(func() { readHead, readWhole = oldHead, oldWhole })
	return heads, wholes
}

func TestIdentifyGivesCopiesOneNumber(t *testing.T) {
	mediatest.BothLayouts(t, func(t *testing.T, db *sql.DB) {
		dir := t.TempDir()
		a := libraryFile(t, db, filepath.Join(dir, "a.png"), fileBytes(1, 5000))
		b := libraryFile(t, db, filepath.Join(dir, "b.png"), fileBytes(1, 5000))
		c := libraryFile(t, db, filepath.Join(dir, "c.png"), fileBytes(2, 5000))
		_, wholes := countReads(t)
		id := newIdentifier(db)
		for path, want := range map[string]identifyOutcome{a: identFresh, c: identFresh} {
			if got := identifyFile(t, id, path, false, stalePolicy{}); got != want {
				t.Errorf("%s: outcome %v, want %v", filepath.Base(path), got, want)
			}
		}
		if got := identifyFile(t, id, b, false, stalePolicy{}); got != identCopy {
			t.Errorf("b: outcome %v, want a copy", got)
		}
		ea, eb, ec := entryOf(t, db, a), entryOf(t, db, b), entryOf(t, db, c)
		if ea.content == 0 || ea.content != eb.content || ec.content == 0 || ec.content == ea.content {
			t.Errorf("content numbers: a %d, b %d, c %d", ea.content, eb.content, ec.content)
		}
		st, _ := os.Stat(a)
		if ea.size != 5000 || ea.seenSize != 5000 || ea.seenMtime != st.ModTime().UnixMilli() || len(ea.hash) != 64 || ea.hash != eb.hash || ea.hash == ec.hash {
			t.Errorf("a is recorded as %+v", ea)
		}
		if wholes.Load() != 0 {
			t.Errorf("%d small file(s) were read a second time", wholes.Load())
		}
		// Nothing changed: nothing is read.
		heads, _ := countReads(t)
		if got := identifyFile(t, id, b, false, stalePolicy{}); got != identUnchanged || heads.Load() != 0 {
			t.Errorf("again: outcome %v after %d read(s)", got, heads.Load())
		}
	})
}

// A file over 3 MB is known by its hash to the end, which is read once, when
// the file gets its number: nothing else of the content is read for it.
func TestIdentifyReadsALargeFileToTheEnd(t *testing.T) {
	mediatest.BothLayouts(t, func(t *testing.T, db *sql.DB) {
		dir := t.TempDir()
		size := media.ContentHeadBytes + 4096
		same := fileBytes(1, size)
		tail := fileBytes(1, size)
		tail[size-1]++
		small := libraryFile(t, db, filepath.Join(dir, "small.png"), fileBytes(9, 5000))
		x := libraryFile(t, db, filepath.Join(dir, "x.mp4"), same)
		_, wholes := countReads(t)
		id := newIdentifier(db)
		identifyFile(t, id, small, false, stalePolicy{})
		if got := identifyFile(t, id, x, false, stalePolicy{}); got != identFresh || wholes.Load() != 1 || len(entryOf(t, db, x).whole) != 64 {
			t.Fatalf("x: outcome %v, %d whole read(s), whole %q", got, wholes.Load(), entryOf(t, db, x).whole)
		}
		y := libraryFile(t, db, filepath.Join(dir, "y.mp4"), same)
		if got := identifyFile(t, id, y, false, stalePolicy{}); got != identCopy {
			t.Errorf("y: outcome %v, want a copy", got)
		}
		z := libraryFile(t, db, filepath.Join(dir, "z.mp4"), tail)
		if got := identifyFile(t, id, z, false, stalePolicy{}); got != identFresh {
			t.Errorf("z differs in its last byte: outcome %v", got)
		}
		ex, ey, ez := entryOf(t, db, x), entryOf(t, db, y), entryOf(t, db, z)
		if ex.content != ey.content || ez.content == ex.content || ex.hash != ez.hash {
			t.Errorf("numbers x %d y %d z %d; heads equal %v", ex.content, ey.content, ez.content, ex.hash == ez.hash)
		}
		if len(ez.whole) != 64 || ex.whole == ez.whole || entryOf(t, db, small).whole != "" {
			t.Errorf("whole-file hashes: x %q z %q small %q", ex.whole, ez.whole, entryOf(t, db, small).whole)
		}
		// x, y and z, once each.
		if wholes.Load() != 3 {
			t.Errorf("%d whole reads, want 3", wholes.Load())
		}
	})
}

func TestIdentifyKnowsTheNamesOfALinkedFileWithoutReadingIt(t *testing.T) {
	mediatest.BothLayouts(t, func(t *testing.T, db *sql.DB) {
		dir := t.TempDir()
		a := libraryFile(t, db, filepath.Join(dir, "a.png"), fileBytes(1, 5000))
		if !fileid.CanLink(a) {
			t.Skip("no hard links here")
		}
		b := filepath.Join(dir, "b.png")
		if err := os.Link(a, b); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO media (path) VALUES (?)`, b); err != nil {
			t.Fatal(err)
		}
		id := newIdentifier(db)
		identifyFile(t, id, a, false, stalePolicy{})
		heads, _ := countReads(t)
		if got := identifyFile(t, id, b, false, stalePolicy{}); got != identLinked || heads.Load() != 0 {
			t.Errorf("b: outcome %v after %d read(s)", got, heads.Load())
		}
		ea, eb := entryOf(t, db, a), entryOf(t, db, b)
		if ea.content != eb.content || eb.hash != ea.hash || eb.size != 5000 || eb.seenFileID == "" || eb.seenFileID != ea.seenFileID {
			t.Errorf("a %+v, b %+v", ea, eb)
		}
	})
}

// results gives an entry one of everything that is worked out from its bytes,
// and two things that are not.
func results(t *testing.T, db *sql.DB, path string) {
	t.Helper()
	for _, stmt := range []string{
		`INSERT OR IGNORE INTO category (label) VALUES ('Suggested'), ('General')`,
		`INSERT INTO media_tag_by_category (media_path, tag_label, category_label, time_stamp) VALUES (?1, 'cat', 'Suggested', 0), (?1, 'mine', 'General', 0)`,
		`UPDATE media SET width = 10, height = 20, description = 'a cat' WHERE path = ?1`,
	} {
		if _, err := db.Exec(stmt, path); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	if _, err := media.ReplaceFaces(db, path, "m", []media.NewFace{{W: 1, H: 1, Score: 1, Vec: []float32{1, 0}}}, 1); err != nil {
		t.Fatal(err)
	}
	if err := media.UpsertEmbedding(db, path, "m", []float32{1, 0}, 1); err != nil {
		t.Fatal(err)
	}
}

type resultState struct {
	suggested, general, embeddings, faces, scans int
	hasSize, described                           bool
}

func resultsOf(t *testing.T, db *sql.DB, path string) resultState {
	t.Helper()
	var r resultState
	if err := db.QueryRow(`SELECT
		(SELECT COUNT(*) FROM media_tag_by_category WHERE media_path = ?1 AND category_label = 'Suggested'),
		(SELECT COUNT(*) FROM media_tag_by_category WHERE media_path = ?1 AND category_label = 'General'),
		(SELECT COUNT(*) FROM media_embedding WHERE media_path = ?1),
		(SELECT COUNT(*) FROM face WHERE media_path = ?1),
		(SELECT COUNT(*) FROM face_scan WHERE media_path = ?1),
		(SELECT width IS NOT NULL AND height IS NOT NULL FROM media WHERE path = ?1),
		(SELECT COALESCE(description, '') <> '' FROM media WHERE path = ?1)`, path).
		Scan(&r.suggested, &r.general, &r.embeddings, &r.faces, &r.scans, &r.hasSize, &r.described); err != nil {
		t.Fatal(err)
	}
	return r
}

var (
	allResults = resultState{suggested: 1, general: 1, embeddings: 1, faces: 1, scans: 1, hasSize: true, described: true}
	// What is left when the file has other bytes: what a person wrote.
	ownResults = resultState{general: 1, described: true}
)

func TestIdentifyNoticesATouchedAndAChangedFile(t *testing.T) {
	mediatest.BothLayouts(t, func(t *testing.T, db *sql.DB) {
		dir := t.TempDir()
		a := libraryFile(t, db, filepath.Join(dir, "a.png"), fileBytes(1, 5000))
		id := newIdentifier(db)
		identifyFile(t, id, a, false, stalePolicy{})
		results(t, db, a)
		before := entryOf(t, db, a)

		later := time.Now().Add(time.Hour).Truncate(time.Second)
		if err := os.Chtimes(a, later, later); err != nil {
			t.Fatal(err)
		}
		if got := identifyFile(t, id, a, false, stalePolicy{}); got != identUnchanged {
			t.Errorf("a new date only: outcome %v", got)
		}
		if e := entryOf(t, db, a); e.content != before.content || e.seenMtime != later.UnixMilli() || resultsOf(t, db, a) != allResults {
			t.Errorf("after a new date: %+v, results %+v", e, resultsOf(t, db, a))
		}

		if err := os.WriteFile(a, fileBytes(2, 5000), 0o644); err != nil {
			t.Fatal(err)
		}
		// Nothing is cleared unless that was asked for.
		touched := entryOf(t, db, a)
		if got := identifyFile(t, id, a, false, stalePolicy{}); got != identStale || entryOf(t, db, a) != touched || resultsOf(t, db, a) != allResults {
			t.Errorf("other bytes, not asked to redo: outcome %v, entry %+v, results %+v", got, entryOf(t, db, a), resultsOf(t, db, a))
		}
		if got := identifyFile(t, id, a, false, stalePolicy{redo: true}); got != identChanged {
			t.Errorf("other bytes: outcome %v", got)
		}
		if e := entryOf(t, db, a); e.content == before.content || e.hash == before.hash || resultsOf(t, db, a) != ownResults {
			t.Errorf("after other bytes: %+v (was %+v), results %+v", e, before, resultsOf(t, db, a))
		}
	})
}

// With Overwrite a file is read even when its size and date are as before.
func TestIdentifyWithOverwriteReadsAFileThatLooksUnchanged(t *testing.T) {
	mediatest.BothLayouts(t, func(t *testing.T, db *sql.DB) {
		a := libraryFile(t, db, filepath.Join(t.TempDir(), "a.png"), fileBytes(1, 5000))
		id := newIdentifier(db)
		identifyFile(t, id, a, false, stalePolicy{})
		st, _ := os.Stat(a)
		if err := os.WriteFile(a, fileBytes(2, 5000), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(a, st.ModTime(), st.ModTime()); err != nil {
			t.Fatal(err)
		}
		if got := identifyFile(t, id, a, false, stalePolicy{}); got != identUnchanged {
			t.Errorf("without Overwrite: outcome %v", got)
		}
		if got := identifyFile(t, id, a, true, stalePolicy{redo: true}); got != identChanged {
			t.Errorf("with Overwrite: outcome %v", got)
		}
	})
}

// An entry hashed before its file was changed has results of the old bytes.
func TestIdentifyLeavesAnEntryWhoseHashIsOutOfDateUnlessAskedToRedoIt(t *testing.T) {
	mediatest.BothLayouts(t, func(t *testing.T, db *sql.DB) {
		dir := t.TempDir()
		a := libraryFile(t, db, filepath.Join(dir, "a.png"), fileBytes(1, 5000))
		fine := libraryFile(t, db, filepath.Join(dir, "fine.png"), fileBytes(3, 5000))
		head, err := readHead(fine)
		if err != nil {
			t.Fatal(err)
		}
		// fine's size was never stored: that is unknown, not different.
		if _, err := db.Exec(`UPDATE media SET hash = 'old', size = 6000 WHERE path = ?1; UPDATE media SET hash = ?3, size = 0 WHERE path = ?2`, a, fine, head); err != nil {
			t.Fatal(err)
		}
		results(t, db, a)
		results(t, db, fine)
		id := newIdentifier(db)
		if got := identifyFile(t, id, a, false, stalePolicy{}); got != identStale {
			t.Errorf("outcome %v, want it left alone", got)
		}
		if e := entryOf(t, db, a); e.content != 0 || e.hash != "old" || e.size != 6000 || resultsOf(t, db, a) != allResults {
			t.Errorf("left alone: %+v, results %+v", e, resultsOf(t, db, a))
		}
		if got := identifyFile(t, id, fine, false, stalePolicy{}); got != identFresh || resultsOf(t, db, fine) != allResults {
			t.Errorf("fine: outcome %v, results %+v", got, resultsOf(t, db, fine))
		}
		if got := identifyFile(t, id, a, false, stalePolicy{redo: true}); got != identChanged {
			t.Errorf("asked to redo: outcome %v", got)
		}
		if e := entryOf(t, db, a); e.content == 0 || e.hash == "old" || e.size != 5000 || resultsOf(t, db, a) != ownResults {
			t.Errorf("redone: %+v, results %+v", e, resultsOf(t, db, a))
		}
	})
}

// A rescan would replace a face somebody named.
func TestAChangedFileKeepsFacesAssignedByHand(t *testing.T) {
	mediatest.BothLayouts(t, func(t *testing.T, db *sql.DB) {
		a := libraryFile(t, db, filepath.Join(t.TempDir(), "a.png"), fileBytes(1, 5000))
		id := newIdentifier(db)
		identifyFile(t, id, a, false, stalePolicy{})
		results(t, db, a)
		if _, err := db.Exec(`INSERT INTO person (name, created_at) VALUES ('Ada', 1); UPDATE face SET person_id = 1, assigned_by = 'user'`); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(a, fileBytes(2, 6000), 0o644); err != nil {
			t.Fatal(err)
		}
		identifyFile(t, id, a, false, stalePolicy{redo: true})
		want := ownResults
		want.faces, want.scans = 1, 1
		if got := resultsOf(t, db, a); got != want {
			t.Errorf("results %+v, want %+v", got, want)
		}
	})
}

// An entry from before content numbers that looks like a copy is given its
// number first, so that the new file is known as its copy at once.
func TestIdentifyLooksAtAnOlderEntryWithTheSameStoredHashFirst(t *testing.T) {
	mediatest.BothLayouts(t, func(t *testing.T, db *sql.DB) {
		dir := t.TempDir()
		old := libraryFile(t, db, filepath.Join(dir, "old.png"), fileBytes(1, 5000))
		head, _ := readHead(old)
		if _, err := db.Exec(`UPDATE media SET hash = ? WHERE path = ?`, head, old); err != nil {
			t.Fatal(err)
		}
		fresh := libraryFile(t, db, filepath.Join(dir, "new.png"), fileBytes(1, 5000))
		id := newIdentifier(db)
		if got := identifyFile(t, id, fresh, false, stalePolicy{}); got != identCopy {
			t.Errorf("outcome %v, want a copy", got)
		}
		if a, b := entryOf(t, db, old), entryOf(t, db, fresh); a.content == 0 || a.content != b.content {
			t.Errorf("old %d, new %d", a.content, b.content)
		}
	})
}

func TestIdentifyTwoIdenticalLargeFilesAtOnce(t *testing.T) {
	db := mediatest.NewLibrary(t, true)
	dir := t.TempDir()
	data := fileBytes(1, media.ContentHeadBytes+4096)
	var paths []string
	for _, name := range []string{"a.mp4", "b.mp4", "c.mp4", "d.mp4"} {
		paths = append(paths, libraryFile(t, db, filepath.Join(dir, name), data))
	}
	id := newIdentifier(db)
	// Workers read at the same time; one committer decides, as in a job.
	prepared := make(chan *seenFile, len(paths))
	var wg sync.WaitGroup
	for _, p := range paths {
		wg.Go(func() {
			f, err := seeFile(p)
			if err == nil {
				err = id.prepare(context.Background(), f, false)
			}
			if err != nil {
				t.Error(err)
			}
			prepared <- f
		})
	}
	wg.Wait()
	close(prepared)
	for f := range prepared {
		if _, err := id.settle(context.Background(), f, false, stalePolicy{}); err != nil {
			t.Fatal(err)
		}
	}
	var contents, numbered int
	if err := db.QueryRow(`SELECT (SELECT COUNT(*) FROM content), (SELECT COUNT(DISTINCT content_id) FROM media WHERE content_id IS NOT NULL)`).Scan(&contents, &numbered); err != nil || contents != 1 || numbered != 1 {
		t.Errorf("%d content row(s), %d number(s) in use (%v); want one of each", contents, numbered, err)
	}
}

func TestNoIdentifierForALibraryWithoutTheColumns(t *testing.T) {
	db := setupItemOpsDB(t)
	if newIdentifier(db) != nil {
		t.Error("an identifier for a table without content columns")
	}
}

// A large file that was moved is known by its hash, whatever date it has. A
// content from a build that read a large file to the end only when another
// started the same way can be without that hash while none of its files can
// be read. A file that was moved keeps its date: that settles it.
func TestIdentifyALargeFileWhoseOnlyCopyIsGone(t *testing.T) {
	data := fileBytes(1, media.ContentHeadBytes+4096)
	start := func(t *testing.T, older bool) (db *sql.DB, id *identifier, dir, x, hidden string, date time.Time) {
		db = mediatest.NewLibrary(t, true)
		dir = t.TempDir()
		x = libraryFile(t, db, filepath.Join(dir, "x.mp4"), data)
		id = newIdentifier(db)
		identifyFile(t, id, x, false, stalePolicy{})
		if older {
			olderContent(t, db, x)
		}
		st, _ := os.Stat(x)
		hidden = filepath.Join(t.TempDir(), "x.mp4")
		if err := os.Rename(x, hidden); err != nil {
			t.Fatal(err)
		}
		return db, id, dir, x, hidden, st.ModTime()
	}
	t.Run("another date", func(t *testing.T) {
		db, id, dir, x, _, date := start(t, false)
		moved := libraryFile(t, db, filepath.Join(dir, "moved.mp4"), data)
		later := date.Add(time.Hour)
		if err := os.Chtimes(moved, later, later); err != nil {
			t.Fatal(err)
		}
		if got := identifyFile(t, id, moved, false, stalePolicy{}); got != identCopy || entryOf(t, db, moved).content != entryOf(t, db, x).content {
			t.Errorf("outcome %v, content %d and %d", got, entryOf(t, db, moved).content, entryOf(t, db, x).content)
		}
	})
	t.Run("older build, the same date", func(t *testing.T) {
		db, id, dir, x, _, date := start(t, true)
		moved := libraryFile(t, db, filepath.Join(dir, "moved.mp4"), data)
		if err := os.Chtimes(moved, date, date); err != nil {
			t.Fatal(err)
		}
		if got := identifyFile(t, id, moved, false, stalePolicy{}); got != identCopy || entryOf(t, db, moved).content != entryOf(t, db, x).content {
			t.Errorf("outcome %v, content %d and %d", got, entryOf(t, db, moved).content, entryOf(t, db, x).content)
		}
	})
	t.Run("older build, another date", func(t *testing.T) {
		db, id, dir, x, hidden, date := start(t, true)
		other := libraryFile(t, db, filepath.Join(dir, "other.mp4"), data)
		later := date.Add(time.Hour)
		if err := os.Chtimes(other, later, later); err != nil {
			t.Fatal(err)
		}
		if got := identifyFile(t, id, other, false, stalePolicy{}); got != identFresh || entryOf(t, db, other).content == entryOf(t, db, x).content {
			t.Fatalf("nothing to compare with: outcome %v, content %d and %d", got, entryOf(t, db, other).content, entryOf(t, db, x).content)
		}
		// The file is back, and a third one has it read: one content.
		if err := os.Rename(hidden, x); err != nil {
			t.Fatal(err)
		}
		third := libraryFile(t, db, filepath.Join(dir, "third.mp4"), data)
		if got := identifyFile(t, id, third, false, stalePolicy{}); got != identCopy {
			t.Errorf("third: outcome %v", got)
		}
		var numbers, contents int
		if err := db.QueryRow(`SELECT (SELECT COUNT(DISTINCT content_id) FROM media), (SELECT COUNT(*) FROM content)`).Scan(&numbers, &contents); err != nil || numbers != 1 || contents != 1 {
			t.Errorf("%d number(s) in use, %d content row(s) (%v); want one of each", numbers, contents, err)
		}
	})
}

// A file of a content from an older build is held against the files of the
// content that are still what the library saw. One that was changed itself,
// and not looked at since, says nothing: the first of the two to be looked at
// stays the content's, and gives the content its hash.
func TestIdentifyHoldsALargeFileOnlyAgainstFilesThatAreAsSeen(t *testing.T) {
	db := mediatest.NewLibrary(t, true)
	dir := t.TempDir()
	size := media.ContentHeadBytes + 4096
	data := fileBytes(1, size)
	other := fileBytes(1, size)
	other[size-1]++
	a := libraryFile(t, db, filepath.Join(dir, "a.mp4"), data)
	if !fileid.CanLink(a) {
		t.Skip("no hard links here")
	}
	b := filepath.Join(dir, "b.mp4")
	if err := os.Link(a, b); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO media (path) VALUES (?)`, b); err != nil {
		t.Fatal(err)
	}
	id := newIdentifier(db)
	identifyFile(t, id, a, false, stalePolicy{})
	identifyFile(t, id, b, false, stalePolicy{})
	olderContent(t, db, a)
	for path, bytes := range map[string][]byte{a: other, b: data} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		libraryBytes(t, path, bytes, time.Now().Add(-time.Hour).Truncate(time.Second))
	}

	_, wholes := countReads(t)
	if got := identifyFile(t, id, b, false, stalePolicy{}); got != identUnchanged || wholes.Load() != 1 || len(entryOf(t, db, b).whole) != 64 {
		t.Errorf("b: outcome %v after %d whole read(s), %+v", got, wholes.Load(), entryOf(t, db, b))
	}
	// a is held against the hash the content has now.
	if got := identifyFile(t, id, a, false, stalePolicy{}); got != identStale {
		t.Errorf("a: outcome %v", got)
	}
}

func libraryBytes(t *testing.T, path string, data []byte, date time.Time) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, date, date); err != nil {
		t.Fatal(err)
	}
}
