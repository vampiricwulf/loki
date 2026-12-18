package main

import (
	"context"
	"database/sql"
	"testing"

	"github.com/stevecastle/shrike/media"
)

// ensureIndexes runs on every start, before the search indexes are checked:
// creating what that check drops would rebuild gigabytes each time.
func TestStartUpDoesNotRecreateDroppedIndexes(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	defer db.Close()
	names := func() map[string]bool {
		rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type = 'index' AND sql IS NOT NULL`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := map[string]bool{}
		for rows.Next() {
			var n string
			if err := rows.Scan(&n); err != nil {
				t.Fatal(err)
			}
			out[n] = true
		}
		return out
	}
	start := func() {
		if err := media.InitializeSchema(db); err != nil {
			t.Fatal(err)
		}
		if err := ensureIndexes(db); err != nil {
			t.Fatal(err)
		}
	}
	start()
	if err := media.EnsureSearchIndexes(context.Background(), db, t.Logf); err != nil {
		t.Fatal(err)
	}
	after := names()
	start()
	for n := range names() {
		if !after[n] {
			t.Errorf("starting again recreated %s", n)
		}
	}
}
