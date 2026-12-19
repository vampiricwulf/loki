// Package mediatest makes libraries for tests that have to pass on both
// layouts, see media/compact.go.
package mediatest

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/stevecastle/shrike/media"
	_ "modernc.org/sqlite"
)

// NewLibrary is an empty library, opened as the server does.
func NewLibrary(t testing.TB, compact bool) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "lib.db")+
		"?_pragma=busy_timeout=5000&_pragma=foreign_keys=ON&_pragma=journal_mode=WAL&_pragma=synchronous=NORMAL&_txlock=immediate")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if compact {
		if err := media.CreateCompactSchema(context.Background(), db); err != nil {
			t.Fatal(err)
		}
	}
	if err := media.InitializeSchema(db); err != nil {
		t.Fatal(err)
	}
	return db
}

// BothLayouts runs the test on an ordinary library and on a compact one.
func BothLayouts(t *testing.T, run func(t *testing.T, db *sql.DB)) {
	t.Helper()
	for name, compact := range map[string]bool{"ordinary": false, "compact": true} {
		t.Run(name, func(t *testing.T) { run(t, NewLibrary(t, compact)) })
	}
}
