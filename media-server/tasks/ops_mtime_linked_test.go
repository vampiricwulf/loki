package tasks

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stevecastle/shrike/fileid"
	"github.com/stevecastle/shrike/jobqueue"
)

// The names of a hard-linked file share one date on disk, so the step must
// not give each of their entries that date. A newer one is the file itself
// having been modified, and still counts.
func TestMtimeOpKeepsTheDateOfALinkedFile(t *testing.T) {
	dir := t.TempDir()
	kept, link, single := filepath.Join(dir, "kept.png"), filepath.Join(dir, "link.png"), filepath.Join(dir, "single.png")
	for _, p := range []string{kept, single} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Link(kept, link); err != nil {
		t.Skipf("no hard links here: %v", err)
	}
	if info, err := fileid.Of(link); err != nil || info.Links < 2 {
		t.Skipf("link count not available: %v", err)
	}
	onDisk := func(p string, ms int64) {
		t.Helper()
		at := time.UnixMilli(ms)
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}

	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	if err := ensureMediaTableSchema(db); err != nil {
		t.Fatal(err)
	}
	stored := func(p string) sql.NullInt64 {
		t.Helper()
		var m sql.NullInt64
		if err := db.QueryRow(`SELECT mtime FROM media WHERE path = ?`, p).Scan(&m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	proc, err := prepareMtimeOp(&ItemRun{Queue: jobqueue.NewQueueWithDB(db), Overwrite: true})
	if err != nil {
		t.Fatal(err)
	}
	run := func(p string) {
		t.Helper()
		commit, err := proc.Process(context.Background(), p, p)
		if err != nil {
			t.Fatal(err)
		}
		if commit != nil {
			if err := commit.Commit(); err != nil {
				t.Fatal(err)
			}
		}
	}

	const own, shared, newer = int64(1_640_000_000_000), int64(1_580_000_000_000), int64(1_700_000_000_000)
	if _, err := db.Exec(`INSERT INTO media (path, mtime) VALUES (?, ?), (?, NULL), (?, ?)`, link, own, kept, single, own); err != nil {
		t.Fatal(err)
	}
	onDisk(kept, shared)
	onDisk(single, shared)

	run(link)
	if got := stored(link); got.Int64 != own {
		t.Errorf("linked file with its own date: stored %d; want %d (kept)", got.Int64, own)
	}
	run(kept)
	if got := stored(kept); got.Int64 != shared {
		t.Errorf("linked file with no date: stored %v; want %d (filled)", got, shared)
	}
	run(single)
	if got := stored(single); got.Int64 != shared {
		t.Errorf("file with one name: stored %d; want %d (Overwrite follows the disk)", got.Int64, shared)
	}
	onDisk(kept, newer)
	run(link)
	if got := stored(link); got.Int64 != newer {
		t.Errorf("linked file modified since: stored %d; want %d", got.Int64, newer)
	}
}
