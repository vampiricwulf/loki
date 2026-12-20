package tasks

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stevecastle/shrike/jobqueue"
	"github.com/stevecastle/shrike/media/mediatest"
	"github.com/stevecastle/shrike/storage"
)

// runOps runs the per-file steps over the paths as a job would, and gives
// back what the job logged.
func runOps(t *testing.T, db *sql.DB, ops string, args []string, paths ...string) string {
	t.Helper()
	q, j := newItemOpsJob(t, db, "process", append([]string{"--ops=" + ops}, args...), strings.Join(paths, "\n"))
	if err := processTask(j, q, nil); err != nil {
		t.Fatalf("process: %v", err)
	}
	if j.State != jobqueue.StateCompleted {
		t.Fatalf("job state %v", j.State)
	}
	return strings.Join(q.GetJob(j.ID).Stdout, "\n")
}

func TestHashStepGivesContentNumbers(t *testing.T) {
	mediatest.BothLayouts(t, func(t *testing.T, db *sql.DB) {
		dir := t.TempDir()
		a := libraryFile(t, db, filepath.Join(dir, "a.png"), fileBytes(1, 5000))
		b := libraryFile(t, db, filepath.Join(dir, "b.png"), fileBytes(1, 5000))
		c := libraryFile(t, db, filepath.Join(dir, "c.png"), fileBytes(2, 7000))
		log := runOps(t, db, "hash", nil, a, b, c)
		ea, eb, ec := entryOf(t, db, a), entryOf(t, db, b), entryOf(t, db, c)
		if ea.content == 0 || ea.content != eb.content || ec.content == 0 || ec.content == ea.content {
			t.Errorf("content numbers a %d, b %d, c %d", ea.content, eb.content, ec.content)
		}
		if len(ec.hash) != 64 || ec.size != 7000 {
			t.Errorf("c is recorded as %+v", ec)
		}
		if !strings.Contains(log, "2 new, 1 a copy") {
			t.Errorf("the log doesn't count them:\n%s", log)
		}
		// Done: the next run reads nothing.
		heads, _ := countReads(t)
		runOps(t, db, "hash", nil, a, b, c)
		if heads.Load() != 0 {
			t.Errorf("%d file(s) read again", heads.Load())
		}
	})
}

// An entry hashed by a build before content numbers gets one without
// Overwrite; with Overwrite every file is read again.
func TestHashStepNumbersWhatWasHashedBeforeAndReadsAllWithOverwrite(t *testing.T) {
	db := mediatest.NewLibrary(t, true)
	a := libraryFile(t, db, filepath.Join(t.TempDir(), "a.png"), fileBytes(1, 5000))
	head, _ := readHead(a)
	if _, err := db.Exec(`UPDATE media SET hash = ?, size = 5000 WHERE path = ?`, head, a); err != nil {
		t.Fatal(err)
	}
	runOps(t, db, "hash", nil, a)
	if entryOf(t, db, a).content == 0 {
		t.Fatal("no content number for an entry that had a hash")
	}
	heads, _ := countReads(t)
	runOps(t, db, "hash", []string{"--overwrite"}, a)
	if heads.Load() != 1 {
		t.Errorf("%d read(s) with Overwrite, want 1", heads.Load())
	}
}

// What a run does with an entry whose results were made from other bytes.
func TestHashStepClearsOutdatedResultsOnlyWhenAskedAndAModelStepRuns(t *testing.T) {
	registerTestOp(t, "test-model")
	modelOps["test-model"] = true
	t.Cleanup(func() { delete(modelOps, "test-model") })
	for name, tc := range map[string]struct {
		ops     string
		args    []string
		cleared bool
		logged  string
	}{
		"not asked":                 {ops: "hash,test-model", logged: "1 have other bytes"},
		"asked, no model step":      {ops: "hash", args: []string{"--hash-redo-changed"}, logged: "1 have other bytes"},
		"asked, by the scheduler":   {ops: "hash,test-model", args: []string{"--hash-redo-changed", "--scheduled"}},
		"asked, with a model step":  {ops: "hash,test-model", args: []string{"--hash-redo-changed"}, cleared: true, logged: "1 changed"},
		"asked, steps listed later": {ops: "test-model,hash", args: []string{"--hash-redo-changed"}, cleared: true, logged: "1 changed"},
	} {
		t.Run(name, func(t *testing.T) {
			db := mediatest.NewLibrary(t, true)
			a := libraryFile(t, db, filepath.Join(t.TempDir(), "a.png"), fileBytes(1, 5000))
			if _, err := db.Exec(`UPDATE media SET hash = 'old', size = 6000 WHERE path = ?`, a); err != nil {
				t.Fatal(err)
			}
			results(t, db, a)
			log := runOps(t, db, tc.ops, tc.args, a)
			e, r := entryOf(t, db, a), resultsOf(t, db, a)
			if tc.cleared {
				if e.content == 0 || e.hash == "old" || r != ownResults {
					t.Errorf("not redone: %+v, results %+v", e, r)
				}
			} else if e.content != 0 || e.hash != "old" || r != allResults {
				t.Errorf("not left alone: %+v, results %+v", e, r)
			}
			if tc.logged != "" && !strings.Contains(log, tc.logged) {
				t.Errorf("the log doesn't say %q:\n%s", tc.logged, log)
			}
		})
	}
}

// A background run doesn't read through a library to give out numbers.
func TestScheduledHashStepSkipsWhatHasAHash(t *testing.T) {
	db := mediatest.NewLibrary(t, true)
	dir := t.TempDir()
	a := libraryFile(t, db, filepath.Join(dir, "a.png"), fileBytes(1, 5000))
	b := libraryFile(t, db, filepath.Join(dir, "b.png"), fileBytes(2, 5000))
	if _, err := db.Exec(`UPDATE media SET hash = 'h', size = 5000 WHERE path = ?`, a); err != nil {
		t.Fatal(err)
	}
	runOps(t, db, "hash", []string{"--scheduled"}, a, b)
	if ea, eb := entryOf(t, db, a), entryOf(t, db, b); ea.content != 0 || ea.hash != "h" || eb.content == 0 {
		t.Errorf("a %+v (want untouched), b %+v (want a number)", ea, eb)
	}
}

// An item in a bucket has no file to look at: it gets a hash and a size as
// before, and no number.
func TestHashStepLeavesBucketItemsAsTheyWere(t *testing.T) {
	db := mediatest.NewLibrary(t, true)
	const item = "s3://tb/uploads/img.jpg"
	if _, err := db.Exec(`INSERT INTO media (path) VALUES (?)`, item); err != nil {
		t.Fatal(err)
	}
	oldReg := storageReg
	SetStorageRegistry(storage.NewRegistry([]storage.Backend{&fakeS3Backend{files: map[string][]byte{item: []byte("s3-bytes")}}}))
	t.Cleanup(func() { storageReg = oldReg })
	for range 2 {
		runOps(t, db, "hash", nil, item)
	}
	if e := entryOf(t, db, item); e.content != 0 || len(e.hash) != 64 || e.size != 8 {
		t.Errorf("recorded as %+v", e)
	}
}

// The hash step still works on a table without the content columns.
func TestHashStepWithoutContentColumns(t *testing.T) {
	db := setupItemOpsDB(t)
	a := filepath.Join(t.TempDir(), "a.png")
	if err := os.WriteFile(a, fileBytes(1, 5000), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO media (path) VALUES (?)`, a); err != nil {
		t.Fatal(err)
	}
	runOps(t, db, "hash", nil, a)
	var hash string
	var size int64
	if err := db.QueryRow(`SELECT hash, size FROM media WHERE path = ?`, a).Scan(&hash, &size); err != nil || len(hash) != 64 || size != 5000 {
		t.Errorf("hash %q, size %d (%v)", hash, size, err)
	}
}
