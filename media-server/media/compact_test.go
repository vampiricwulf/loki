package media

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func openLibrary(t *testing.T, compact bool, pragmas string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "lib.db")+"?_pragma=busy_timeout=5000"+pragmas)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if compact {
		if err := CreateCompactSchema(context.Background(), db); err != nil {
			t.Fatal(err)
		}
	}
	if err := InitializeSchema(db); err != nil {
		t.Fatal(err)
	}
	return db
}

func tagRows(t *testing.T, db *sql.DB) string {
	t.Helper()
	return dump(t, db, `SELECT * FROM media_tag_by_category ORDER BY 1, 2, 3, 5`)
}

func dump(t *testing.T, db *sql.DB, query string) string {
	t.Helper()
	rows, err := db.Query(query)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	out := []string{strings.Join(cols, "|")}
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		out = append(out, fmt.Sprint(vals...))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(out, "\n")
}

func checkCounts(t *testing.T, db *sql.DB) {
	t.Helper()
	if bad := dump(t, db, `SELECT k.label, k.category, k.assignments, (SELECT COUNT(*) FROM file_tag t WHERE t.tag_id = k.id) AS n
		FROM tag_key k WHERE k.assignments <> n`); strings.Contains(bad, "\n") {
		t.Errorf("wrong counts: %s", bad)
	}
}

const twoFiles = `INSERT INTO media (path) VALUES ('a.jpg'), ('b.jpg');
	INSERT INTO media_tag_by_category VALUES ('a.jpg', 'cat', 'General', 1, 0, 100), ('a.jpg', 'dog', 'General', NULL, 0, NULL),
		('a.jpg', 'cat', 'General', 2, 3.5, 100), ('b.jpg', 'cat', 'General', 3, 0, 200), ('b.jpg', 'Ann', 'People', 4, 0, 200);`

// Every way the two programs write tags leaves the same rows in both layouts.
func TestCompactStandInBehavesLikeTheTable(t *testing.T) {
	for name, stmts := range map[string][]string{
		"insert":                               {},
		"insert a file not yet in the library": {`INSERT INTO media_tag_by_category VALUES ('new.jpg', 'cat', 'General', 1, 0, 1)`},
		"insert or ignore":                     {`INSERT OR IGNORE INTO media_tag_by_category (media_path, tag_label, category_label, time_stamp, created_at) VALUES ('a.jpg', 'cat', 'General', 0, 9), ('a.jpg', 'owl', 'General', 0, 9)`},
		"insert or replace":                    {`INSERT OR REPLACE INTO media_tag_by_category VALUES ('a.jpg', 'cat', 'General', 9, 0, 9)`},
		"weight":                               {`UPDATE media_tag_by_category SET weight = 7 WHERE media_path = 'a.jpg' AND tag_label = 'cat'`},
		"time stamp":                           {`UPDATE media_tag_by_category SET time_stamp = 5 WHERE media_path = 'a.jpg' AND tag_label = 'cat' AND time_stamp = 3.5`},
		"label":                                {`UPDATE media_tag_by_category SET tag_label = 'kitten' WHERE tag_label = 'cat'`},
		"label, merging":                       {`UPDATE OR IGNORE media_tag_by_category SET tag_label = 'dog' WHERE tag_label = 'cat'`, `DELETE FROM media_tag_by_category WHERE tag_label = 'cat'`},
		"category":                             {`UPDATE media_tag_by_category SET category_label = 'Animals' WHERE category_label = 'General'`},
		"delete one":                           {`DELETE FROM media_tag_by_category WHERE media_path = 'a.jpg' AND tag_label = 'cat' AND time_stamp = 3.5`},
		"delete by path":                       {`DELETE FROM media_tag_by_category WHERE media_path = 'a.jpg'`},
		"delete by tag":                        {`DELETE FROM media_tag_by_category WHERE tag_label = 'cat'`},
		"delete by category":                   {`DELETE FROM media_tag_by_category WHERE category_label = 'People'`},
		"rename, file first":                   {`UPDATE media SET path = 'c.jpg' WHERE path = 'a.jpg'`, `UPDATE media_tag_by_category SET media_path = 'c.jpg' WHERE media_path = 'a.jpg'`},
		"rename, tags first":                   {`UPDATE media_tag_by_category SET media_path = 'c.jpg' WHERE media_path = 'a.jpg'`, `UPDATE media SET path = 'c.jpg' WHERE path = 'a.jpg'`},
		"move tags to a file":                  {`UPDATE OR IGNORE media_tag_by_category SET media_path = 'b.jpg' WHERE media_path = 'a.jpg'`},
		"remove, file first":                   {`DELETE FROM media WHERE path = 'a.jpg'`, `DELETE FROM media_tag_by_category WHERE media_path = 'a.jpg'`},
		"remove, tags first":                   {`DELETE FROM media_tag_by_category WHERE media_path = 'a.jpg'`, `DELETE FROM media WHERE path = 'a.jpg'`},
		"copy between files":                   {`INSERT INTO media_tag_by_category SELECT 'b.jpg', tag_label, category_label, weight, time_stamp, created_at FROM media_tag_by_category s WHERE media_path = 'a.jpg' AND NOT EXISTS (SELECT 1 FROM media_tag_by_category t WHERE t.media_path = 'b.jpg' AND t.tag_label = s.tag_label AND t.category_label IS s.category_label AND t.time_stamp IS s.time_stamp)`},
		"rename onto, replacing":               {`UPDATE OR REPLACE media SET path = 'b.jpg' WHERE path = 'a.jpg'`, `DELETE FROM media_tag_by_category WHERE media_path = 'b.jpg'`, `UPDATE OR REPLACE media_tag_by_category SET media_path = 'b.jpg' WHERE media_path = 'a.jpg'`},
	} {
		t.Run(name, func(t *testing.T) {
			old, compact := openLibrary(t, false, ""), openLibrary(t, true, "")
			for _, db := range []*sql.DB{old, compact} {
				for _, s := range append([]string{twoFiles}, stmts...) {
					if _, err := db.Exec(s); err != nil {
						t.Fatalf("%s: %v", s, err)
					}
				}
			}
			if name == "rename onto, replacing" {
				// The old table keeps the moved file's tags only if they move
				// last; a numbered file has them from the start.
				if _, err := RecountTags(context.Background(), compact); err != nil {
					t.Fatal(err)
				}
				checkCounts(t, compact)
				return
			}
			if want, got := tagRows(t, old), tagRows(t, compact); want != got {
				t.Errorf("table:\n%s\nstand-in:\n%s", want, got)
			}
			if name != "insert a file not yet in the library" {
				if want, got := dump(t, old, `SELECT path FROM media ORDER BY 1`), dump(t, compact, `SELECT path FROM media ORDER BY 1`); want != got {
					t.Errorf("files: %s, want %s", got, want)
				}
			}
			if name == "insert or replace" {
				// A replaced row doesn't fire the delete trigger; the recount at
				// start-up is for this.
				if _, err := RecountTags(context.Background(), compact); err != nil {
					t.Fatal(err)
				}
			}
			checkCounts(t, compact)
		})
	}
}

func TestCompactInsertTwiceFails(t *testing.T) {
	db := openLibrary(t, true, "")
	const s = `INSERT INTO media_tag_by_category VALUES ('a.jpg', 'cat', 'General', 1, 0, 1)`
	if _, err := db.Exec(s); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(s); err == nil {
		t.Error("the same tag went in twice")
	}
	checkCounts(t, db)
}

func TestDeletedFileTakesItsTags(t *testing.T) {
	db := openLibrary(t, true, "")
	for _, s := range []string{twoFiles, `DELETE FROM media WHERE path = 'b.jpg'`, `INSERT INTO media (path) VALUES ('c.jpg')`} {
		if _, err := db.Exec(s); err != nil {
			t.Fatal(err)
		}
	}
	var left, reused int
	if err := db.QueryRow(`SELECT (SELECT COUNT(*) FROM file_tag WHERE file_id = 2), (SELECT COUNT(*) FROM media WHERE id = 2)`).Scan(&left, &reused); err != nil {
		t.Fatal(err)
	}
	if left != 0 || reused != 0 {
		t.Errorf("%d tags left, number used again: %d", left, reused)
	}
	checkCounts(t, db)
}

// A file replaced by a rename leaves tag rows behind when foreign keys are off,
// as in the viewer. They must not show, and the recount clears them.
func TestReplacedFileLeavesNothing(t *testing.T) {
	for _, fk := range []string{"OFF", "ON"} {
		db := openLibrary(t, true, "&_pragma=foreign_keys="+fk)
		for _, s := range []string{twoFiles, `UPDATE OR REPLACE media SET path = 'b.jpg' WHERE path = 'a.jpg'`} {
			if _, err := db.Exec(s); err != nil {
				t.Fatal(err)
			}
		}
		if got := tagRows(t, db); strings.Contains(got, "Ann") || strings.Count(got, "\n") != 3 {
			t.Errorf("foreign keys %s: %s", fk, got)
		}
		if _, err := RecountTags(context.Background(), db); err != nil {
			t.Fatal(err)
		}
		var rows int
		if err := db.QueryRow(`SELECT COUNT(*) FROM file_tag`).Scan(&rows); err != nil || rows != 3 {
			t.Errorf("foreign keys %s: %d rows, %v", fk, rows, err)
		}
		checkCounts(t, db)
	}
}

func TestRecountTags(t *testing.T) {
	db := openLibrary(t, true, "")
	for _, s := range []string{twoFiles, `UPDATE tag_key SET assignments = 99 WHERE label = 'cat'`} {
		if _, err := db.Exec(s); err != nil {
			t.Fatal(err)
		}
	}
	for _, want := range []int{1, 0} {
		if n, err := RecountTags(context.Background(), db); err != nil || n != want {
			t.Errorf("fixed %d (%v), want %d", n, err, want)
		}
	}
	checkCounts(t, db)
}

// Tags of files that are gone are removed, wherever their numbers are among
// the others, and those of all other files stay.
func TestRecountTagsRemovesLeftovers(t *testing.T) {
	db := openLibrary(t, true, "")
	if _, err := RecountTags(context.Background(), db); err != nil {
		t.Fatalf("empty library: %v", err)
	}
	if _, err := db.Exec(twoFiles); err != nil {
		t.Fatal(err)
	}
	before := tagRows(t, db)
	if _, err := db.Exec(`INSERT INTO file_tag (file_id, tag_id, time_stamp)
		SELECT n.id, k.id, 0 FROM (SELECT -5 AS id UNION SELECT MAX(id) + 1 FROM media UNION SELECT MAX(id) + 7 FROM media) n, tag_key k`); err != nil {
		t.Fatal(err)
	}
	if _, err := RecountTags(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := db.QueryRow(`SELECT COUNT(*) FROM file_tag WHERE file_id NOT IN (SELECT id FROM media)`).Scan(&left); err != nil || left != 0 {
		t.Errorf("%d left, %v", left, err)
	}
	if after := tagRows(t, db); after != before {
		t.Errorf("changed from\n%s\nto\n%s", before, after)
	}
	checkCounts(t, db)
}

func TestInitializeSchemaLeavesCompactAlone(t *testing.T) {
	db := openLibrary(t, true, "")
	if _, err := db.Exec(twoFiles); err != nil {
		t.Fatal(err)
	}
	before := dump(t, db, `SELECT name, sql FROM sqlite_master ORDER BY name`) + tagRows(t, db)
	if err := InitializeSchema(db); err != nil {
		t.Fatal(err)
	}
	if err := EnsureSearchIndexesAtStartup(db); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DROP INDEX IF EXISTS idx_media_list`); err != nil {
		t.Fatal(err)
	}
	if after := dump(t, db, `SELECT name, sql FROM sqlite_master ORDER BY name`) + tagRows(t, db); after != before {
		t.Errorf("changed from\n%s\nto\n%s", before, after)
	}
	for compact, db := range map[bool]*sql.DB{true: db, false: openLibrary(t, false, "")} {
		if got, err := IsCompact(db); err != nil || got != compact {
			t.Errorf("IsCompact = %v, %v; want %v", got, err, compact)
		}
	}
}

// The viewer's tests make compact libraries from this file.
func TestCompactSchemaFile(t *testing.T) {
	const file = "../testdata/compact-schema.json"
	want, err := json.MarshalIndent(append(compactSchema, fmt.Sprintf("PRAGMA user_version = %d", CompactVersion)), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("UPDATE_GOLDEN") != "" {
		if err := os.WriteFile(file, append(want, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(file)
	if err != nil || strings.ReplaceAll(string(got), "\r\n", "\n") != string(want)+"\n" {
		t.Errorf("%s is out of date (%v): run this test with UPDATE_GOLDEN=1", file, err)
	}
}
