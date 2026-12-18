package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
)

type lineFixture struct {
	Media []struct {
		Path        string      `json:"path"`
		Description *string     `json:"description"`
		Width       *int        `json:"width"`
		Height      *int        `json:"height"`
		Tags        [][2]string `json:"tags"`
	} `json:"media"`
	Cases []struct {
		Name       string      `json:"name"`
		Predicates []Predicate `json:"predicates"`
		Paths      []string    `json:"paths"`
	} `json:"cases"`
}

var lineSQLGolden = filepath.Join(sourceDir(), "testdata", "line-search-sql.json")

func loadLineFixture(t *testing.T) lineFixture {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(sourceDir(), "testdata", "line-search.json"))
	if err != nil {
		t.Fatal(err)
	}
	var f lineFixture
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	return f
}

func lineFixtureDB(t *testing.T, f lineFixture) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`CREATE TABLE media (path TEXT PRIMARY KEY, description TEXT, hash TEXT, elo REAL, battles INTEGER, width INTEGER, height INTEGER, mtime INTEGER)`)
	exec(`CREATE TABLE tag (label TEXT PRIMARY KEY, category_label TEXT, weight REAL)`)
	exec(`CREATE TABLE media_tag_by_category (media_path TEXT, tag_label TEXT, category_label TEXT, weight REAL, time_stamp REAL, created_at INTEGER)`)
	for _, m := range f.Media {
		exec(`INSERT INTO media (path, description, width, height) VALUES (?, ?, ?, ?)`, m.Path, m.Description, m.Width, m.Height)
		for _, tag := range m.Tags {
			exec(`INSERT OR IGNORE INTO tag (label, category_label) VALUES (?, ?)`, tag[0], tag[1])
			exec(`INSERT INTO media_tag_by_category (media_path, tag_label, category_label) VALUES (?, ?, ?)`, m.Path, tag[0], tag[1])
		}
	}
	// A stray row without a path must not turn every exclusion into "nothing"
	// (x NOT IN (..., NULL) is never true).
	exec(`INSERT INTO media_tag_by_category (media_path, tag_label, category_label) VALUES (NULL, 'smile', 'Suggested')`)
	return db
}

func TestLineQueryResults(t *testing.T) {
	f := loadLineFixture(t)
	db := lineFixtureDB(t, f)
	for _, c := range f.Cases {
		t.Run(c.Name, func(t *testing.T) {
			q, params := BuildMediaQuery(c.Predicates, "LINE")
			rows, err := db.Query(`SELECT path FROM (`+q+`) WHERE path IS NOT NULL`, params...)
			if err != nil {
				t.Fatalf("%v\n%s", err, q)
			}
			defer rows.Close()
			got := []string{}
			for rows.Next() {
				var p string
				if err := rows.Scan(&p); err != nil {
					t.Fatal(err)
				}
				got = append(got, p)
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			want := append([]string{}, c.Paths...)
			sort.Strings(got)
			sort.Strings(want)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("got %q\nwant %q\n%s", got, want, q)
			}
		})
	}
}

// The desktop app has its own copy of this builder. Both are held to one
// recorded set of statements, so a change on either side alone fails a test.
// LINE_SQL_UPDATE=1 rewrites the record after an intended change.
func TestLineQuerySQLMatchesRecord(t *testing.T) {
	f := loadLineFixture(t)
	type stmt struct {
		Name   string `json:"name"`
		SQL    string `json:"sql"`
		Params []any  `json:"params"`
	}
	got := []stmt{}
	for _, c := range f.Cases {
		q, params := BuildMediaQuery(c.Predicates, "LINE")
		got = append(got, stmt{c.Name, q, params})
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(got); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("LINE_SQL_UPDATE") == "1" {
		if err := os.WriteFile(lineSQLGolden, buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(lineSQLGolden)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(buf.Bytes(), bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n"))) {
		t.Errorf("statements differ from %s; run with LINE_SQL_UPDATE=1 if intended, and update src/main/query-sql.ts", lineSQLGolden)
	}
}

// Exact tags alone read the same rows, with the same tag weight and timestamp
// columns, as the intersection search they replace.
func TestLineQueryExactTagsMatchAND(t *testing.T) {
	preds := []Predicate{
		{Type: "tag", Value: "a"}, {Type: "tag", Value: "b"}, {Type: "tag", Value: "c", Exclude: true},
	}
	lineSQL, lineParams := BuildMediaQuery(preds, "LINE")
	andSQL, andParams := BuildMediaQuery(preds, "AND")
	if lineSQL != andSQL || !reflect.DeepEqual(lineParams, andParams) {
		t.Errorf("LINE %s %v\nAND  %s %v", lineSQL, lineParams, andSQL, andParams)
	}
}

func TestAllAndPredicatesLine(t *testing.T) {
	// Similarity chips narrow a line whatever it holds, so the scan can be
	// restricted to the line's matches even when it has an any group.
	preds := []Predicate{{Type: "tag", Value: "a", Any: true}, {Type: "tag", Value: "b", Any: true, Join: "OR"}, {Type: "visual", Value: "x"}}
	if !allAndPredicates(preds, "LINE") {
		t.Error("LINE should allow filter-first similarity search")
	}
}
