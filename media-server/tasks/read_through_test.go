package tasks

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stevecastle/shrike/media"
	"github.com/stevecastle/shrike/media/mediatest"
)

// The contents a build left without their whole-file hash, which read a large
// file to the end only when another started the same way, get that hash from
// a Hash run over their files. The run reads every file of such a content,
// and not one for all of them: the number covered only how they start.

func TestHashStepReadsTheFilesOfOlderContentsToTheEnd(t *testing.T) {
	for name, compact := range map[string]bool{"ordinary": false, "compact": true} {
		t.Run(name, func(t *testing.T) { hashStepReadsOlderContents(t, compact) })
	}
}

func hashStepReadsOlderContents(t *testing.T, compact bool) {
	size := media.ContentHeadBytes + 4096
	data := fileBytes(1, size)
	other := fileBytes(1, size)
	other[size-1]++

	t.Run("a file of its own", func(t *testing.T) {
		dir := t.TempDir()
		db := mediatest.NewLibrary(t, compact)
		a := write(t, filepath.Join(dir, "a.mp4"), data)
		ingest(t, db, dir)
		olderContent(t, db, a)
		heads, wholes := countReads(t)
		log := runOps(t, db, "hash", nil, a)
		if e := entryOf(t, db, a); len(e.whole) != 64 || wholes.Load() != 1 || !strings.Contains(log, "1 content(s) over") {
			t.Errorf("%+v after %d whole read(s)\n%s", e, wholes.Load(), log)
		}
		// It is done, and another run reads nothing.
		heads.Store(0)
		wholes.Store(0)
		if runOps(t, db, "hash", nil, a); heads.Load()+wholes.Load() != 0 {
			t.Errorf("%d head and %d whole read(s) on the next run", heads.Load(), wholes.Load())
		}
	})

	t.Run("a file with two names", func(t *testing.T) {
		dir := needLinks(t)
		db := mediatest.NewLibrary(t, compact)
		a, b := linkedTwiceOlder(t, db, dir, data)
		_, wholes := countReads(t)
		runOps(t, db, "hash", []string{"--workers=1"}, a, b)
		if ea, eb := entryOf(t, db, a), entryOf(t, db, b); len(ea.whole) != 64 || ea.content != eb.content || wholes.Load() != 1 {
			t.Errorf("a %+v, b %+v after %d whole read(s)", ea, eb, wholes.Load())
		}
	})

	// Two workers that have a name each wait for one read.
	t.Run("a file with two names, both looked at at once", func(t *testing.T) {
		dir := needLinks(t)
		db := mediatest.NewLibrary(t, compact)
		a, b := linkedTwiceOlder(t, db, dir, data)
		var reads atomic.Int64
		old := readWhole
		readWhole = func(ctx context.Context, path string) (string, error) {
			reads.Add(1)
			time.Sleep(300 * time.Millisecond)
			return old(ctx, path)
		}
		runOps(t, db, "hash", []string{"--workers=2"}, a, b)
		readWhole = old
		if ea, eb := entryOf(t, db, a), entryOf(t, db, b); len(ea.whole) != 64 || ea.content != eb.content || reads.Load() != 1 {
			t.Errorf("a %+v, b %+v after %d whole read(s)", ea, eb, reads.Load())
		}
	})

	t.Run("two files that are equal", func(t *testing.T) {
		dir := t.TempDir()
		db := mediatest.NewLibrary(t, compact)
		a := write(t, filepath.Join(dir, "a.mp4"), data)
		b := write(t, filepath.Join(dir, "b.mp4"), data)
		ingest(t, db, dir)
		olderContent(t, db, a)
		_, wholes := countReads(t)
		log := runOps(t, db, "hash", []string{"--workers=1"}, a, b)
		if ea, eb := entryOf(t, db, a), entryOf(t, db, b); len(ea.whole) != 64 || ea.content != eb.content || wholes.Load() != 2 || strings.Contains(log, "ends otherwise") {
			t.Errorf("a %+v, b %+v after %d whole read(s)\n%s", ea, eb, wholes.Load(), log)
		}
	})

	// oddOne is an older content of two files, of which b ends otherwise.
	oddOne := func(t *testing.T) (db *sql.DB, a, b string) {
		dir := needLinks(t)
		db = mediatest.NewLibrary(t, compact)
		a, b = linkedTwiceOlder(t, db, dir, data)
		writtenAgain(t, b, other)
		stampAsSeen(t, db, b)
		return db, a, b
	}

	t.Run("two files, of which one ends otherwise", func(t *testing.T) {
		for _, order := range []string{"a first", "b first"} {
			t.Run(order, func(t *testing.T) {
				db, a, b := oddOne(t)
				results(t, db, b)
				paths := []string{a, b}
				if order == "b first" {
					paths = []string{b, a}
				}
				_, wholes := countReads(t)
				log := runOps(t, db, "hash", []string{"--workers=1"}, paths...)
				ea, eb := entryOf(t, db, a), entryOf(t, db, b)
				if ea.content == eb.content || len(ea.whole) != 64 || len(eb.whole) != 64 || ea.whole == eb.whole {
					t.Errorf("a %+v, b %+v", ea, eb)
				}
				if wholes.Load() != 2 || !strings.Contains(log, "1 entry had a file that ends otherwise") || resultsOf(t, db, b) != allResults {
					t.Errorf("%d whole read(s), results %+v\n%s", wholes.Load(), resultsOf(t, db, b), log)
				}
			})
		}
	})

	t.Run("a file that can't be read", func(t *testing.T) {
		db, a, b := oddOne(t)
		was := entryOf(t, db, a)
		old := readWhole
		readWhole = func(ctx context.Context, path string) (string, error) {
			if path == b {
				return "", os.ErrPermission
			}
			return old(ctx, path)
		}
		log := runOps(t, db, "hash", []string{"--workers=1"}, a)
		readWhole = old
		// The content waits: a's hash would not say what b holds.
		if ea, eb := entryOf(t, db, a), entryOf(t, db, b); ea != was || eb.content != ea.content || strings.Contains(log, "content(s) over") {
			t.Fatalf("a %+v (was %+v), b %+v\n%s", ea, was, eb, log)
		}
		runOps(t, db, "hash", []string{"--workers=1"}, a)
		if ea, eb := entryOf(t, db, a), entryOf(t, db, b); ea.content == eb.content || len(ea.whole) != 64 || len(eb.whole) != 64 {
			t.Errorf("once it can be read: a %+v, b %+v", ea, eb)
		}
	})

	// The run reads files that look as they did, and can find one that was
	// changed with the size and date it had. Its results are not cleared for
	// that, and its content waits.
	t.Run("a file that starts otherwise now", func(t *testing.T) {
		dir := t.TempDir()
		db := mediatest.NewLibrary(t, compact)
		a := write(t, filepath.Join(dir, "a.mp4"), data)
		ingest(t, db, dir)
		olderContent(t, db, a)
		results(t, db, a)
		was := entryOf(t, db, a)
		st, err := os.Stat(a)
		if err != nil {
			t.Fatal(err)
		}
		file, err := os.OpenFile(a, os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.WriteAt([]byte{data[0] + 1}, 0); err != nil {
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(a, st.ModTime(), st.ModTime()); err != nil {
			t.Fatal(err)
		}
		log := runOps(t, db, "hash", nil, a)
		if e := entryOf(t, db, a); e != was || resultsOf(t, db, a) != allResults || !strings.Contains(log, "1 have other bytes") {
			t.Errorf("%+v (was %+v), %+v\n%s", e, was, resultsOf(t, db, a), log)
		}
	})

	t.Run("a run that was stopped goes on where it was", func(t *testing.T) {
		dir := t.TempDir()
		db := mediatest.NewLibrary(t, compact)
		a := write(t, filepath.Join(dir, "a.mp4"), data)
		x := write(t, filepath.Join(dir, "x.mp4"), fileBytes(5, size))
		ingest(t, db, dir)
		olderContent(t, db, a)
		olderContent(t, db, x)
		runOps(t, db, "hash", nil, a)
		_, wholes := countReads(t)
		runOps(t, db, "hash", []string{"--workers=1"}, a, x)
		if wholes.Load() != 1 || len(entryOf(t, db, x).whole) != 64 {
			t.Errorf("%d whole read(s), x %+v", wholes.Load(), entryOf(t, db, x))
		}
	})

	t.Run("not by the scheduler", func(t *testing.T) {
		dir := t.TempDir()
		db := mediatest.NewLibrary(t, compact)
		a := write(t, filepath.Join(dir, "a.mp4"), data)
		ingest(t, db, dir)
		olderContent(t, db, a)
		heads, wholes := countReads(t)
		runOps(t, db, "hash", []string{"--scheduled"}, a)
		if heads.Load()+wholes.Load() != 0 || entryOf(t, db, a).whole != "" {
			t.Errorf("%d head and %d whole read(s), %+v", heads.Load(), wholes.Load(), entryOf(t, db, a))
		}
	})
}

// Ingest leaves a file that is as it was to the Hash step, whatever its
// content has.
func TestIngestDoesNotReadAnOlderContentThatDidNotChange(t *testing.T) {
	dir := t.TempDir()
	db := mediatest.NewLibrary(t, true)
	a := write(t, filepath.Join(dir, "a.mp4"), fileBytes(1, media.ContentHeadBytes+4096))
	ingest(t, db, dir)
	olderContent(t, db, a)
	heads, wholes := countReads(t)
	if ingest(t, db, dir); heads.Load()+wholes.Load() != 0 || entryOf(t, db, a).whole != "" {
		t.Errorf("%d head and %d whole read(s), %+v", heads.Load(), wholes.Load(), entryOf(t, db, a))
	}
}

// A new copy can't be held against a content from an older build while one
// of that content's files can't be read: the content waits, and the copy has
// a number of its own until then.
func TestANewLargeCopyWaitsForAnOlderContentThatCannotBeRead(t *testing.T) {
	dir := t.TempDir()
	db := mediatest.NewLibrary(t, true)
	data := fileBytes(1, media.ContentHeadBytes+4096)
	a := write(t, filepath.Join(dir, "a.mp4"), data)
	b := write(t, filepath.Join(dir, "b.mp4"), data)
	ingest(t, db, dir)
	olderContent(t, db, a)
	n := write(t, filepath.Join(dir, "n.mp4"), data)

	old := readWhole
	readWhole = func(ctx context.Context, path string) (string, error) {
		if path == b {
			return "", os.ErrPermission
		}
		return old(ctx, path)
	}
	ingest(t, db, dir)
	readWhole = old
	ea, eb, en := entryOf(t, db, a), entryOf(t, db, b), entryOf(t, db, n)
	if ea.whole != "" || eb.content != ea.content || en.content == ea.content || len(en.whole) != 64 {
		t.Fatalf("a %+v, b %+v, n %+v", ea, eb, en)
	}

	// It can be read again: they were one content all along.
	runOps(t, db, "hash", nil, a, b)
	ea, eb, en = entryOf(t, db, a), entryOf(t, db, b), entryOf(t, db, n)
	var contents int
	if err := db.QueryRow(`SELECT COUNT(*) FROM content`).Scan(&contents); err != nil {
		t.Fatal(err)
	}
	if ea.content != en.content || eb.content != en.content || ea.whole != en.whole || contents != 1 {
		t.Errorf("a %+v, b %+v, n %+v, %d content row(s)", ea, eb, en, contents)
	}
}
