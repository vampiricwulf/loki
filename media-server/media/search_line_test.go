package media

import (
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

func lineCondition(raw []byte) string {
	return `line:"` + base64.RawURLEncoding.EncodeToString(raw) + `"`
}

// A job started from a search line has to run on the files the search shows:
// the cases are the ones the library search itself is tested with.
func TestJobLineConditionMatchesSearch(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "testdata", "line-search.json"))
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Media []struct {
			Path        string      `json:"path"`
			Description *string     `json:"description"`
			Width       *int        `json:"width"`
			Height      *int        `json:"height"`
			Tags        [][2]string `json:"tags"`
		} `json:"media"`
		Cases []struct {
			Name       string          `json:"name"`
			Predicates json.RawMessage `json:"predicates"`
			Paths      []string        `json:"paths"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if err := InitializeSchema(db); err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for _, m := range f.Media {
		exec(`INSERT INTO media (path, description, width, height) VALUES (?, ?, ?, ?)`, m.Path, m.Description, m.Width, m.Height)
		for _, tag := range m.Tags {
			exec(`INSERT OR IGNORE INTO category (label) VALUES (?)`, tag[1])
			exec(`INSERT OR IGNORE INTO tag (label, category_label) VALUES (?, ?)`, tag[0], tag[1])
			exec(`INSERT INTO media_tag_by_category (media_path, tag_label, category_label) VALUES (?, ?, ?)`, m.Path, tag[0], tag[1])
		}
	}
	for _, c := range f.Cases {
		t.Run(c.Name, func(t *testing.T) {
			got, err := GetPathsByQuery(db, lineCondition(c.Predicates))
			if err != nil {
				t.Fatal(err)
			}
			got = append([]string{}, got...)
			want := append([]string{}, c.Paths...)
			sort.Strings(got)
			sort.Strings(want)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("got %q\nwant %q", got, want)
			}
		})
	}
	t.Run("combines with other conditions", func(t *testing.T) {
		got, err := GetPathsByQuery(db, lineCondition([]byte(`[{"type":"term","value":"berry"}]`))+` tagcount:>1`)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, []string{`D:\pics\b.jpg`}) {
			t.Errorf("got %q", got)
		}
	})
}

// A job must never fall back to "everything" because its search was damaged or
// came from a newer viewer.
func TestJobLineConditionFailsClosed(t *testing.T) {
	for name, q := range map[string]string{
		"not base64":       `line:"***"`,
		"not json":         lineCondition([]byte("nope")),
		"empty":            lineCondition([]byte("[]")),
		"empty value":      lineCondition([]byte(`[{"type":"term","value":""}]`)),
		"unknown type":     lineCondition([]byte(`[{"type":"tag","value":"a"},{"type":"future","value":"b"}]`)),
		"unknown excluded": lineCondition([]byte(`[{"type":"future","value":"b","exclude":true}]`)),
		"similarity":       lineCondition([]byte(`[{"type":"visual","value":"b"}]`)),
	} {
		node, err := NewParser(q).Parse()
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if clause, _ := node.ToSQL(); strings.TrimSpace(clause) != "1=0" {
			t.Errorf("%s: %s; want 1=0", name, clause)
		}
	}
}
