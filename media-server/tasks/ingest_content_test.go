package tasks

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stevecastle/shrike/embedindex"
	"github.com/stevecastle/shrike/fileid"
	"github.com/stevecastle/shrike/jobqueue"
	"github.com/stevecastle/shrike/media"
	"github.com/stevecastle/shrike/media/mediatest"
)

// ingest runs Ingest over a folder and gives back the job's log and the files
// it hands to the next node.
func ingest(t *testing.T, db *sql.DB, dir string, args ...string) (log string, out []string) {
	t.Helper()
	q, j := newItemOpsJob(t, db, "ingest", append([]string{"--recursive"}, args...), dir)
	opts, _ := parseIngestOptions(j.Arguments)
	if err := ingestLocalTaskWithOptions(j, q, nil, opts); err != nil {
		t.Fatalf("ingest: %v", err)
	}
	if j.State != jobqueue.StateCompleted {
		t.Fatalf("job state %v", j.State)
	}
	return strings.Join(q.GetJob(j.ID).Stdout, "\n"), q.GetJob(j.ID).OutputFiles
}

func ingestWith(t *testing.T, db *sql.DB, dir string, args ...string) (string, error) {
	t.Helper()
	log, _ := ingest(t, db, dir, args...)
	return log, nil
}

func write(t *testing.T, path string, data []byte) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func inLibrary(t *testing.T, db *sql.DB, path string) bool {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM media WHERE path = ?`, path).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n == 1
}

func TestIngestIdentifiesNewFilesAndGivesACopyItsResults(t *testing.T) {
	mediatest.BothLayouts(t, func(t *testing.T, db *sql.DB) {
		dir := t.TempDir()
		a := write(t, filepath.Join(dir, "a.png"), fileBytes(1, 5000))
		ingest(t, db, dir)
		if e := entryOf(t, db, a); e.content == 0 || len(e.hash) != 64 || e.size != 5000 {
			t.Fatalf("a is recorded as %+v", e)
		}
		results(t, db, a)
		model := ActiveEmbedModel().ID
		if _, err := db.Exec(`UPDATE media_embedding SET model = ?`, model); err != nil {
			t.Fatal(err)
		}
		SetVectorIndexForModel(embedindex.New(), model)
		t.Cleanup(func() { SetVectorIndex(nil) })

		b := write(t, filepath.Join(dir, "sub", "b.png"), fileBytes(1, 5000))
		c := write(t, filepath.Join(dir, "c.png"), fileBytes(2, 5000))
		log, out := ingest(t, db, dir)
		if entryOf(t, db, b).content != entryOf(t, db, a).content || entryOf(t, db, c).content == entryOf(t, db, a).content {
			t.Errorf("content numbers a %d, b %d, c %d", entryOf(t, db, a).content, entryOf(t, db, b).content, entryOf(t, db, c).content)
		}
		want := resultState{suggested: 1, embeddings: 1, faces: 1, scans: 1, hasSize: true, described: true}
		if got := resultsOf(t, db, b); got != want {
			t.Errorf("the copy has %+v, want %+v", got, want)
		}
		if got := resultsOf(t, db, c); got != (resultState{}) {
			t.Errorf("the other file has %+v", got)
		}
		if len(out) != 2 {
			t.Errorf("output files %v", out)
		}
		if !strings.Contains(log, "1 a copy") {
			t.Errorf("the log doesn't say what was found:\n%s", log)
		}
	})
}

// A file that was moved or renamed keeps its entry, with everything on it.
func TestIngestRecognisesAMovedFile(t *testing.T) {
	for name, move := range map[string]func(t *testing.T, from, to string){
		"renamed": func(t *testing.T, from, to string) {
			if err := os.Rename(from, to); err != nil {
				t.Fatal(err)
			}
		},
		// To another drive: a new file with the same bytes, and the old one gone.
		"copied and deleted": func(t *testing.T, from, to string) {
			data, err := os.ReadFile(from)
			if err != nil {
				t.Fatal(err)
			}
			write(t, to, data)
			if err := os.Remove(from); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			mediatest.BothLayouts(t, func(t *testing.T, db *sql.DB) {
				dir := t.TempDir()
				old := write(t, filepath.Join(dir, "old", "a.png"), fileBytes(1, 5000))
				kept := write(t, filepath.Join(dir, "old", "kept.png"), fileBytes(3, 5000))
				ingest(t, db, dir)
				results(t, db, old)
				if _, err := db.Exec(`UPDATE media SET elo = 1234, mtime = 42 WHERE path = ?`, old); err != nil {
					t.Fatal(err)
				}
				now := filepath.Join(dir, "new", "b.png")
				if err := os.MkdirAll(filepath.Dir(now), 0o755); err != nil {
					t.Fatal(err)
				}
				move(t, old, now)

				log, _ := ingest(t, db, dir)
				if inLibrary(t, db, old) || !inLibrary(t, db, now) || !inLibrary(t, db, kept) {
					t.Fatalf("old entry there: %v, new: %v, the other: %v\n%s", inLibrary(t, db, old), inLibrary(t, db, now), inLibrary(t, db, kept), log)
				}
				if got := resultsOf(t, db, now); got != allResults {
					t.Errorf("the entry has %+v at its new path", got)
				}
				var elo float64
				var mtime, entries int64
				if err := db.QueryRow(`SELECT elo, mtime, (SELECT COUNT(*) FROM media) FROM media WHERE path = ?`, now).Scan(&elo, &mtime, &entries); err != nil || elo != 1234 || mtime != 42 || entries != 2 {
					t.Errorf("elo %v, date %v, %d entries (%v)", elo, mtime, entries, err)
				}
				st, _ := os.Stat(now)
				if e := entryOf(t, db, now); e.seenMtime != st.ModTime().UnixMilli() || e.content == 0 {
					t.Errorf("recorded as %+v", e)
				}
				if !strings.Contains(log, "1 moved") {
					t.Errorf("the log doesn't say so:\n%s", log)
				}
			})
		})
	}
}

// A copy whose original is still there is a copy, and stays one when the
// original goes later: only a file Ingest has just found can be a moved one.
func TestIngestKeepsACopyAnEntryOfItsOwn(t *testing.T) {
	db := mediatest.NewLibrary(t, true)
	dir := t.TempDir()
	a := write(t, filepath.Join(dir, "a.png"), fileBytes(1, 5000))
	ingest(t, db, dir)
	b := write(t, filepath.Join(dir, "b.png"), fileBytes(1, 5000))
	ingest(t, db, dir)
	if !inLibrary(t, db, a) || !inLibrary(t, db, b) {
		t.Fatal("a copy took its original's entry")
	}
	// Both have tags of their own; then a's file goes.
	for _, p := range []string{a, b} {
		if _, err := db.Exec(`INSERT INTO media_tag_by_category (media_path, tag_label, category_label, time_stamp) VALUES (?, 'mine', 'General', 0)`, p); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(a); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(b, later, later); err != nil {
		t.Fatal(err)
	}
	ingest(t, db, dir)
	if !inLibrary(t, db, a) || !inLibrary(t, db, b) {
		t.Error("an entry with tags of its own was dropped")
	}
}

func TestIngestNoticesChangedFiles(t *testing.T) {
	mediatest.BothLayouts(t, func(t *testing.T, db *sql.DB) {
		dir := t.TempDir()
		touched := write(t, filepath.Join(dir, "touched.png"), fileBytes(1, 5000))
		changed := write(t, filepath.Join(dir, "changed.png"), fileBytes(2, 5000))
		ingest(t, db, dir)
		results(t, db, touched)
		results(t, db, changed)
		was := entryOf(t, db, changed)
		later := time.Now().Add(time.Hour).Truncate(time.Second)
		if err := os.Chtimes(touched, later, later); err != nil {
			t.Fatal(err)
		}
		write(t, changed, fileBytes(3, 6000))

		// Not asked to redo anything: it is counted and left.
		log, out := ingest(t, db, dir)
		if e := entryOf(t, db, touched); e.seenMtime != later.UnixMilli() || resultsOf(t, db, touched) != allResults {
			t.Errorf("touched: %+v, %+v", e, resultsOf(t, db, touched))
		}
		if e := entryOf(t, db, changed); e != was || resultsOf(t, db, changed) != allResults {
			t.Errorf("changed, not asked: %+v (was %+v), %+v", e, was, resultsOf(t, db, changed))
		}
		if len(out) != 0 || !strings.Contains(log, "1 have other bytes") {
			t.Errorf("output %v\n%s", out, log)
		}

		log, out = ingest(t, db, dir, "--redo-changed")
		if e := entryOf(t, db, changed); e.content == was.content || e.size != 6000 || resultsOf(t, db, changed) != ownResults {
			t.Errorf("changed, asked: %+v, %+v", e, resultsOf(t, db, changed))
		}
		// It goes to the next node, which works it out again.
		if len(out) != 1 || out[0] != changed || !strings.Contains(log, "1 changed") {
			t.Errorf("output %v\n%s", out, log)
		}
		// The content nothing holds any more is gone.
		var contents int
		if err := db.QueryRow(`SELECT COUNT(*) FROM content`).Scan(&contents); err != nil || contents != 2 {
			t.Errorf("%d content rows (%v), want 2", contents, err)
		}
	})
}

// Entries from before content numbers are the Hash step's to read, not Ingest's.
func TestIngestLeavesOlderEntriesToTheHashStep(t *testing.T) {
	db := mediatest.NewLibrary(t, true)
	dir := t.TempDir()
	a := libraryFile(t, db, filepath.Join(dir, "a.png"), fileBytes(1, 5000))
	heads, _ := countReads(t)
	_, out := ingest(t, db, dir)
	if heads.Load() != 0 || entryOf(t, db, a).content != 0 || len(out) != 0 {
		t.Errorf("%d read(s), content %d, output %v", heads.Load(), entryOf(t, db, a).content, out)
	}
}

func TestIngestKnowsANewNameOfALinkedFile(t *testing.T) {
	db := mediatest.NewLibrary(t, true)
	dir := t.TempDir()
	a := write(t, filepath.Join(dir, "a.png"), fileBytes(1, 5000))
	if !fileid.CanLink(a) {
		t.Skip("no hard links here")
	}
	ingest(t, db, dir)
	b := filepath.Join(dir, "b.png")
	if err := os.Link(a, b); err != nil {
		t.Fatal(err)
	}
	heads, _ := countReads(t)
	ingest(t, db, dir)
	if heads.Load() != 0 || entryOf(t, db, a).content == 0 || entryOf(t, db, b).content != entryOf(t, db, a).content || !inLibrary(t, db, a) {
		t.Errorf("%d read(s); content a %d, b %d", heads.Load(), entryOf(t, db, a).content, entryOf(t, db, b).content)
	}
}

// Ingest still works on a table without the content columns.
func TestIngestWithoutContentColumns(t *testing.T) {
	db := setupItemOpsDB(t)
	dir := t.TempDir()
	a := write(t, filepath.Join(dir, "a.png"), fileBytes(1, 5000))
	_, out := ingest(t, db, dir)
	if len(out) != 1 || out[0] != a {
		t.Errorf("output %v", out)
	}
}

// A new file that copies entries a build before content numbers hashed.
func TestIngestOfACopyOfEntriesHashedBefore(t *testing.T) {
	db := mediatest.NewLibrary(t, true)
	dir := t.TempDir()
	a := hashedBefore(t, db, filepath.Join(dir, "a.png"), fileBytes(1, 5000))
	b := hashedBefore(t, db, filepath.Join(dir, "b.png"), fileBytes(1, 5000))
	results(t, db, a)
	c := write(t, filepath.Join(dir, "c.png"), fileBytes(1, 5000))
	log, _ := ingest(t, db, dir)
	ea, eb, ec := entryOf(t, db, a), entryOf(t, db, b), entryOf(t, db, c)
	if ea.content == 0 || eb.content != ea.content || ec.content != ea.content {
		t.Errorf("content a %d, b %d, c %d\n%s", ea.content, eb.content, ec.content, log)
	}
	if want := "2 entries from before content numbers got theirs too"; !strings.Contains(log, want) {
		t.Errorf("the log does not say %q:\n%s", want, log)
	}
	if got := resultsOf(t, db, c); got.suggested != 1 || got.faces != 1 || !got.hasSize {
		t.Errorf("the new copy has %+v", got)
	}
}

// A file over 3 MB is read to the end when it gets its number, so that one
// written again with the same size and the same start is known by its end,
// with no other file of its content to hold it against.
func TestIngestNoticesALargeFileOfItsOwnWrittenAgainWithAnotherEnd(t *testing.T) {
	mediatest.BothLayouts(t, func(t *testing.T, db *sql.DB) {
		dir := t.TempDir()
		size := media.ContentHeadBytes + 4096
		data := fileBytes(1, size)
		a := write(t, filepath.Join(dir, "a.mp4"), data)
		_, wholes := countReads(t)
		ingest(t, db, dir)
		was := entryOf(t, db, a)
		if len(was.whole) != 64 || wholes.Load() != 1 {
			t.Fatalf("%+v after %d whole read(s)", was, wholes.Load())
		}
		results(t, db, a)

		// The same bytes with a new date are the content's.
		later := time.Now().Add(time.Hour).Truncate(time.Second)
		write(t, a, data)
		if err := os.Chtimes(a, later, later); err != nil {
			t.Fatal(err)
		}
		if log, _ := ingest(t, db, dir); strings.Contains(log, "other bytes") || entryOf(t, db, a).seenMtime != later.UnixMilli() {
			t.Fatalf("the same bytes: %+v\n%s", entryOf(t, db, a), log)
		}
		was = entryOf(t, db, a)

		data[size-1]++
		write(t, a, data)
		log, out := ingest(t, db, dir)
		if e := entryOf(t, db, a); e != was || resultsOf(t, db, a) != allResults {
			t.Errorf("not asked: %+v (was %+v), %+v", e, was, resultsOf(t, db, a))
		}
		if len(out) != 0 || !strings.Contains(log, "1 have other bytes") {
			t.Errorf("output %v\n%s", out, log)
		}
		log, out = ingest(t, db, dir, "--redo-changed")
		if e := entryOf(t, db, a); e.content == was.content || len(e.whole) != 64 || e.whole == was.whole || resultsOf(t, db, a) != ownResults {
			t.Errorf("asked: %+v (was %+v), %+v", e, was, resultsOf(t, db, a))
		}
		if len(out) != 1 || out[0] != a || !strings.Contains(log, "1 changed") {
			t.Errorf("output %v\n%s", out, log)
		}
	})
}
