package dbqueue

import (
	"context"
	"database/sql"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func openTest(t *testing.T, busyMs string) *sql.DB {
	t.Helper()
	db, err := Open("file:" + filepath.ToSlash(filepath.Join(t.TempDir(), "q.sqlite")) +
		"?_pragma=busy_timeout=" + busyMs + "&_pragma=journal_mode=WAL&_txlock=immediate")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`CREATE TABLE t (n INTEGER)`); err != nil {
		t.Fatal(err)
	}
	return db
}

// SQLite alone lets whichever writer happens to look first have the lock, so
// one can lose for seconds.
func TestWritersGoInTheOrderTheyAsked(t *testing.T) {
	db := openTest(t, "5000")
	stmt, err := db.Prepare(`INSERT INTO t VALUES (?)`)
	if err != nil {
		t.Fatal(err)
	}
	defer stmt.Close()
	holder, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 9; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var err error
			switch i % 3 {
			case 0:
				_, err = db.Exec(`INSERT INTO t VALUES (?)`, i)
			case 1:
				_, err = stmt.Exec(i)
			default:
				var tx *sql.Tx
				if tx, err = db.Begin(); err == nil {
					if _, err = tx.Exec(`INSERT INTO t VALUES (?)`, i); err == nil {
						err = tx.Commit()
					}
				}
			}
			if err != nil {
				t.Errorf("writer %d: %v", i, err)
			}
		}()
		time.Sleep(30 * time.Millisecond)
	}
	if err := holder.Rollback(); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	rows, err := db.Query(`SELECT n FROM t ORDER BY rowid`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []int
	for rows.Next() {
		var n int
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		got = append(got, n)
	}
	if want := []int{0, 1, 2, 3, 4, 5, 6, 7, 8}; !reflect.DeepEqual(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
}

func TestReadsDoNotQueue(t *testing.T) {
	db := openTest(t, "5000")
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	var n int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM t`).Scan(&n); err != nil {
		t.Errorf("read beside a writer: %v", err)
	}
	if _, err := db.ExecContext(ctx, `PRAGMA query_only = OFF`); err != nil {
		t.Errorf("pragma beside a writer: %v", err)
	}
}

func TestCancelledWriterLeavesTheQueue(t *testing.T) {
	db := openTest(t, "5000")
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := db.ExecContext(ctx, `INSERT INTO t VALUES (1)`); err == nil {
		t.Error("write went ahead of the open transaction")
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := db.Exec(`INSERT INTO t VALUES (2)`); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("next writer waited %v for a turn nobody had", d)
	}
}

// Code that writes outside the transaction it holds would wait for itself.
func TestWriterWaitingForItselfFailsInsteadOfHanging(t *testing.T) {
	old := maxWait
	maxWait = 50 * time.Millisecond
	defer func() { maxWait = old }()
	db := openTest(t, "50")
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := db.Exec(`INSERT INTO t VALUES (1)`); done <- err }()
	select {
	case err := <-done:
		if err == nil {
			t.Error("write went ahead of the open transaction")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("still waiting")
	}
	// The one that gave up must not have handed on a turn it never had.
	if _, err := tx.Exec(`INSERT INTO t VALUES (2)`); err != nil {
		t.Error(err)
	}
	if err := tx.Commit(); err != nil {
		t.Error(err)
	}
	if _, err := db.Exec(`INSERT INTO t VALUES (3)`); err != nil {
		t.Error(err)
	}
}
