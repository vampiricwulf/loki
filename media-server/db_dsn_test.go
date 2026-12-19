package main

import (
	"database/sql"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func TestSqliteDSNOpensInWALMode(t *testing.T) {
	db, err := sql.Open("sqlite", sqliteDSN(filepath.Join(t.TempDir(), "lib.sqlite")))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var mode string
	if err := db.QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil {
		t.Fatal(err)
	}
	if mode != "wal" {
		t.Fatalf("journal_mode = %q, want wal", mode)
	}
	var sync, busy int
	_ = db.QueryRow(`PRAGMA synchronous`).Scan(&sync)
	_ = db.QueryRow(`PRAGMA busy_timeout`).Scan(&busy)
	if sync != 1 || busy != 5000 {
		t.Fatalf("synchronous = %d (want 1/NORMAL), busy_timeout = %d (want 5000)", sync, busy)
	}
}

// Reading and then writing in one transaction failed at once, without waiting,
// when somebody else committed in between (SQLITE_BUSY_SNAPSHOT).
func TestConcurrentReadThenWriteTransactionsAllSucceed(t *testing.T) {
	db, err := sql.Open("sqlite", sqliteDSN(filepath.Join(t.TempDir(), "lib.sqlite")))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE n (v INTEGER); INSERT INTO n VALUES (0)`); err != nil {
		t.Fatal(err)
	}
	const writers, rounds = 4, 50
	errs := make(chan error, writers)
	for i := 0; i < writers; i++ {
		go func() {
			errs <- func() error {
				for r := 0; r < rounds; r++ {
					tx, err := db.Begin()
					if err != nil {
						return err
					}
					var v int
					if err = tx.QueryRow(`SELECT v FROM n`).Scan(&v); err == nil {
						_, err = tx.Exec(`UPDATE n SET v = ?`, v+1)
					}
					if err != nil {
						_ = tx.Rollback()
						return err
					}
					if err := tx.Commit(); err != nil {
						return err
					}
				}
				return nil
			}()
		}()
	}
	for i := 0; i < writers; i++ {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	var v int
	if err := db.QueryRow(`SELECT v FROM n`).Scan(&v); err != nil || v != writers*rounds {
		t.Fatalf("counted %d (%v), want %d", v, err, writers*rounds)
	}
}
