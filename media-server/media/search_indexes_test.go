package media

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func schemaDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	if err := InitializeSchema(db); err != nil {
		t.Fatal(err)
	}
	return db
}

func queryPlan(t *testing.T, db *sql.DB, query string, args ...any) string {
	t.Helper()
	rows, err := db.Query("EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatalf("%v\n%s", err, query)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	return strings.Join(plan, "\n")
}

// A search reads the files of a tag, or every file, out of one index. Reading
// the rows themselves is one random disk read per file.
func TestSearchesReadOnlyTheSearchIndexes(t *testing.T) {
	db := schemaDB(t)
	// An index an older build left behind must not win over the search ones.
	if _, err := db.Exec(`CREATE INDEX IF NOT EXISTS idx_mtc_tag_label ON media_tag_by_category(tag_label);
		CREATE INDEX IF NOT EXISTS idx_mtbc_tag_label ON media_tag_by_category(tag_label);
		CREATE INDEX IF NOT EXISTS idx_mtbc_tag_category ON media_tag_by_category(tag_label, category_label)`); err != nil {
		t.Fatal(err)
	}
	if err := EnsureSearchIndexes(context.Background(), db, t.Logf); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("../testdata/line-search-sql.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name   string `json:"name"`
		SQL    string `json:"sql"`
		Params []any  `json:"params"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil || len(cases) == 0 {
		t.Fatalf("golden file: %v, %d cases", err, len(cases))
	}
	for _, c := range cases {
		for _, line := range strings.Split(queryPlan(t, db, c.SQL, c.Params...), "\n") {
			if strings.HasPrefix(line, "SEARCH mtcw") || strings.HasPrefix(line, "SEARCH media_tag_by_category") {
				if strings.Contains(line, "tag_label=") && !strings.Contains(line, "COVERING INDEX idx_mtbc_tag_files") {
					t.Errorf("%s: %s", c.Name, line)
				}
			}
			if line == "SCAN media" && !strings.Contains(c.SQL, "media.description") && !strings.Contains(c.SQL, "media.hash") {
				t.Errorf("%s: reads every media row: %s", c.Name, line)
			}
		}
	}
}

func TestEnsureSearchIndexesCanRunAgain(t *testing.T) {
	db := schemaDB(t)
	for i := 0; i < 2; i++ {
		if err := EnsureSearchIndexes(context.Background(), db, t.Logf); err != nil {
			t.Fatal(err)
		}
	}
}

// Each of these repeats the start of another index, so it only costs space and
// slows every tag write.
func TestEnsureSearchIndexesDropsTheOnesTheyReplace(t *testing.T) {
	db := schemaDB(t)
	old := []string{"idx_mtc_tag_label", "idx_mtbc_tag_label", "idx_mtbc_media_path", "idx_media_path"}
	if _, err := db.Exec(`CREATE INDEX IF NOT EXISTS idx_mtc_tag_label ON media_tag_by_category(tag_label);
		CREATE INDEX IF NOT EXISTS idx_mtbc_tag_label ON media_tag_by_category(tag_label);
		CREATE INDEX IF NOT EXISTS idx_mtbc_media_path ON media_tag_by_category(media_path);
		CREATE INDEX IF NOT EXISTS idx_media_path ON media(path)`); err != nil {
		t.Fatal(err)
	}
	if err := EnsureSearchIndexes(context.Background(), db, t.Logf); err != nil {
		t.Fatal(err)
	}
	// Opening the library again must not bring them back.
	if err := InitializeSchema(db); err != nil {
		t.Fatal(err)
	}
	for _, name := range old {
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name = ?`, name).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Errorf("%s is still there", name)
		}
	}
	for _, q := range []string{
		"SELECT COUNT(*) FROM media_tag_by_category WHERE tag_label = 'a'",
		"SELECT * FROM media_tag_by_category WHERE media_path = 'a'",
		"SELECT * FROM media WHERE path = 'a'",
	} {
		if plan := queryPlan(t, db, q); !strings.HasPrefix(plan, "SEARCH") {
			t.Errorf("%s: %s", q, plan)
		}
	}
}

// Building them locks a big library's database for a minute, which start-up
// must not do to the viewer and the jobs.
func TestStartUpBuildsThemOnlyForASmallLibrary(t *testing.T) {
	for _, c := range []struct {
		lastRow int
		want    bool
	}{{1_000_000, true}, {1_000_001, false}} {
		db := schemaDB(t)
		if _, err := db.Exec(`INSERT INTO media_tag_by_category (rowid, media_path, tag_label, category_label) VALUES (?, 'a', 'b', 'c')`, c.lastRow); err != nil {
			t.Fatal(err)
		}
		if err := EnsureSearchIndexesAtStartup(db); err != nil {
			t.Fatal(err)
		}
		for _, ix := range searchIndexes {
			if got, err := hasIndex(context.Background(), db, ix.name); err != nil || got != c.want {
				t.Errorf("%d tags: %s built = %v (%v), want %v", c.lastRow, ix.name, got, err, c.want)
			}
		}
	}
}

func TestStartupLeavesALibraryWithManyFilesToTheJob(t *testing.T) {
	for _, c := range []struct {
		lastRow int64
		want    bool
	}{{startupIndexMediaLimit, true}, {startupIndexMediaLimit + 1, false}} {
		db, err := sql.Open("sqlite", ":memory:")
		if err != nil {
			t.Fatal(err)
		}
		db.SetMaxOpenConns(1)
		defer db.Close()
		if err := InitializeSchema(db); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO media (rowid, path) VALUES (?, 'a')`, c.lastRow); err != nil {
			t.Fatal(err)
		}
		if err := EnsureSearchIndexesAtStartup(db); err != nil {
			t.Fatal(err)
		}
		if got, err := hasIndex(context.Background(), db, "idx_media_list"); err != nil || got != c.want {
			t.Errorf("%d files: built = %v (%v), want %v", c.lastRow, got, err, c.want)
		}
	}
}
