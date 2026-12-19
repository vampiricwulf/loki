package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math/rand"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/stevecastle/shrike/media"
)

func indexedLibrary(t testing.TB) (db, other *sql.DB) {
	t.Helper()
	dsn := sqliteDSN(filepath.Join(t.TempDir(), "lib.sqlite"))
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err := media.InitializeSchema(db); err != nil {
		t.Fatal(err)
	}
	// Edits come from another program as well.
	if other, err = sql.Open("sqlite", dsn); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		stopLibraryIndex()
		other.Close()
		db.Close()
	})
	return db, other
}

func waitForIndex(t testing.TB, db *sql.DB) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if x := libraryIndex.Load(); x != nil && x.Refresh(context.Background()) {
			return
		}
	}
	t.Fatal("the search index never got ready")
}

func mustExec(t testing.TB, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

func itemLines(t testing.TB, items []mediaItemJSON, pathsOnly bool) []string {
	t.Helper()
	lines := make([]string, len(items))
	for i, it := range items {
		b, err := json.Marshal(it)
		if err != nil {
			t.Fatal(err)
		}
		if lines[i] = string(b); pathsOnly {
			lines[i] = it.Path
		}
	}
	sort.Strings(lines)
	return lines
}

// compareIndex runs a query both ways; the rows must be the same.
func compareIndex(t testing.TB, db *sql.DB, preds []Predicate, mode string) (indexed bool) {
	t.Helper()
	rows, err := indexMediaQuery(context.Background(), db, preds, mode)
	if err == errNotIndexed {
		return false
	}
	if err != nil {
		t.Fatal(err)
	}
	got := make([]mediaItemJSON, len(rows))
	for i, r := range rows {
		got[i] = r.item()
	}
	query, args := BuildMediaQuery(preds, mode)
	res, err := db.Query(query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Close()
	want, err := collectMediaRows(res, scanQueryItem)
	if err != nil {
		t.Fatal(err)
	}
	// Which of a file's tags "any of these" shows is SQLite's pick.
	pathsOnly := strings.Contains(query, "GROUP BY")
	g, w := itemLines(t, got, pathsOnly), itemLines(t, want, pathsOnly)
	if strings.Join(g, "\n") != strings.Join(w, "\n") {
		b, _ := json.Marshal(preds)
		t.Fatalf("mode %q %s\nindex (%d):\n%s\nSQL (%d):\n%s", mode, b, len(g), strings.Join(g, "\n"), len(w), strings.Join(w, "\n"))
	}
	return true
}

func TestIndexAnswersLikeSQL(t *testing.T) {
	db, other := indexedLibrary(t)
	rn := rand.New(rand.NewSource(7))
	pick := func(s ...string) string { return s[rn.Intn(len(s))] }
	labels := []string{"cat", "Cat", "black_cat", "black cat", "dog (big)", "2b (nier:automata)", "sky", "rare"}
	category := map[string]string{"cat": "Suggested", "Cat": "Other", "black_cat": "Suggested", "black cat": "Other", "dog (big)": "Suggested", "2b (nier:automata)": "Other", "sky": "Suggested", "rare": "Scenes"}
	for _, c := range []string{"Suggested", "Other", "Scenes"} {
		mustExec(t, db, `INSERT INTO category (label) VALUES (?)`, c)
	}
	for l, c := range category {
		mustExec(t, db, `INSERT INTO tag (label, category_label) VALUES (?, ?)`, l, c)
	}
	path := func() string {
		return pick(`C:\Pics\`, `/photos/Cat 100%/`, `s3://b/x_y/`, `C:\Ünï\`) + pick("IMG_", "cat ", "Sky-", "é_") + fmt.Sprint(rn.Intn(40)) + ".jpg"
	}
	orNull := func(v any) any {
		if rn.Intn(4) == 0 {
			return nil
		}
		return v
	}
	edit := func(d *sql.DB) {
		p := path()
		switch rn.Intn(12) {
		case 0, 1, 2:
			mustExec(t, d, `INSERT OR IGNORE INTO media (path, elo, height, width, mtime, battles) VALUES (?,?,?,?,?,?)`,
				p, orNull(1500.5), orNull(rn.Intn(3)*100), orNull(rn.Intn(3)*100), orNull(1700000000000+rn.Int63n(1000)), orNull(rn.Intn(5)))
		case 3, 4, 5, 6:
			l := labels[rn.Intn(len(labels))]
			mustExec(t, d, `INSERT OR IGNORE INTO media_tag_by_category (media_path, tag_label, category_label, weight, time_stamp, created_at)
				SELECT path, ?, ?, ?, ?, ? FROM media ORDER BY random() LIMIT 3`,
				l, category[l], orNull(nil), float64(rn.Intn(2)*rn.Intn(9)), pickCreated(rn))
		case 7:
			mustExec(t, d, `DELETE FROM media_tag_by_category WHERE media_path = ?`, p)
			mustExec(t, d, `DELETE FROM media WHERE path = ?`, p)
		case 8:
			q := path()
			tx, err := d.Begin()
			if err != nil {
				t.Fatal(err)
			}
			for _, s := range []string{`UPDATE OR REPLACE media SET path = ? WHERE path = ?`, `UPDATE OR REPLACE media_tag_by_category SET media_path = ? WHERE media_path = ?`} {
				if _, err := tx.Exec(s, q, p); err != nil {
					t.Fatal(err)
				}
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
		case 9:
			mustExec(t, d, `UPDATE media SET width = ?, mtime = ? WHERE path = ?`, orNull(rn.Intn(500)), orNull(5), p)
		case 10:
			mustExec(t, d, `UPDATE media_tag_by_category SET weight = ? WHERE media_path = ?`, rn.Float64(), p)
		case 11:
			mustExec(t, d, `DELETE FROM media_tag_by_category WHERE tag_label = ? AND time_stamp > 4`, labels[rn.Intn(len(labels))])
		}
	}
	for i := 0; i < 400; i++ {
		edit(db)
	}
	startLibraryIndex(db)
	waitForIndex(t, db)

	predicate := func() Predicate {
		p := Predicate{Exclude: rn.Intn(4) == 0, Join: pick("", "AND", "OR"), Any: rn.Intn(4) == 0}
		switch rn.Intn(10) {
		case 0, 1, 2, 3:
			p.Type, p.Value = "tag", labels[rn.Intn(len(labels))]
			if rn.Intn(5) == 0 {
				p.Unresolved, p.Value = true, pick("CAT", "black_CAT", "nope")
			} else if rn.Intn(5) == 0 {
				p.Namespace = pick("suggested", "Other")
			}
		case 4:
			p.Type, p.Value, p.Namespace = "tagword", pick("cat", "NIER", "big", "100%"), pick("", "suggested")
		case 5:
			p.Type, p.Value = pick("title", "term"), pick("cat", "IMG 1", "_", "SKY", "É", "é", "%", ".jpg")
		case 6:
			p.Type, p.Value = "path", pick("pics", `C:\P`, "Cat 100", "x_y", "Ünï", "%")
		case 7:
			p.Type, p.Value = "orientation", pick("landscape", "Portrait", "square", "round")
			p.Exclude = p.Exclude && rn.Intn(2) == 0
		case 8:
			p.Type, p.Value = "category", pick("Suggested", "Other", "Scenes", "None")
		case 9:
			p.Type, p.Value, p.Resolved = "similar", "x", []string{path(), path(), path(), path()}
		}
		return p
	}
	indexed := 0
	for i := 0; i < 3000; i++ {
		if i%3 == 0 {
			if rn.Intn(2) == 0 {
				edit(db)
			} else {
				edit(other)
			}
		}
		preds := []Predicate{}
		for n := rn.Intn(5); n > 0; n-- {
			preds = append(preds, predicate())
		}
		if compareIndex(t, db, preds, pick("AND", "OR", "LINE", "")) {
			indexed++
		}
	}
	if indexed < 2000 {
		t.Errorf("the index answered only %d of 3000 queries", indexed)
	}
}

func pickCreated(rn *rand.Rand) any {
	return []any{nil, int64(1700000000), int64(1700000000000), int64(0)}[rn.Intn(4)]
}

// Cases SQL answers in its own way, or that the index can't follow one by one.
func TestIndexStandsAside(t *testing.T) {
	db, other := indexedLibrary(t)
	mustExec(t, db, `INSERT INTO media (path, mtime) VALUES ('/a.jpg', 1), ('/b.jpg', 2)`)
	mustExec(t, db, `INSERT INTO media_tag_by_category VALUES ('/a.jpg', 'sky', 'Suggested', NULL, 0, 1)`)
	startLibraryIndex(db)
	waitForIndex(t, db)
	sky := []Predicate{{Type: "tag", Value: "sky"}}
	if !compareIndex(t, db, sky, "AND") {
		t.Fatal("not answered from the index")
	}
	if compareIndex(t, db, []Predicate{{Type: "description", Value: "x"}}, "AND") {
		t.Error("descriptions aren't in the index")
	}

	mustExec(t, other, `INSERT INTO media_tag_by_category VALUES ('/gone.jpg', 'sky', 'Suggested', NULL, 0, 1)`)
	if compareIndex(t, db, sky, "AND") {
		t.Error("answered although a tagged file has no row")
	}
	mustExec(t, other, `DELETE FROM media_tag_by_category WHERE media_path = '/gone.jpg'`)
	if !compareIndex(t, db, sky, "AND") {
		t.Error("not answered after the stray tag went")
	}

	// Another program's clean-up of the list hides what changed.
	mustExec(t, other, `INSERT INTO media_tag_by_category VALUES ('/b.jpg', 'sky', 'Suggested', NULL, 0, 1)`)
	mustExec(t, other, `DELETE FROM search_change`)
	compareIndex(t, db, sky, "AND")
	waitForIndex(t, db)
	if !compareIndex(t, db, sky, "AND") {
		t.Error("not answered after reading everything again")
	}

	// A tag moved to another category.
	mustExec(t, other, `UPDATE media_tag_by_category SET category_label = 'Other'`)
	for _, c := range []string{"Suggested", "Other"} {
		if !compareIndex(t, db, []Predicate{{Type: "category", Value: c}}, "AND") {
			t.Errorf("category %s not answered", c)
		}
	}
}

// Tagging a file many times writes one entry, and read entries are dropped.
func TestChangeListStaysShort(t *testing.T) {
	db, _ := indexedLibrary(t)
	mustExec(t, db, `INSERT INTO media (path, mtime) VALUES ('/a.jpg', 1)`)
	startLibraryIndex(db)
	waitForIndex(t, db)
	count := func() (n int) {
		if err := db.QueryRow(`SELECT COUNT(*) FROM search_change`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := count()
	for i := 0; i < 40; i++ {
		mustExec(t, db, `INSERT INTO media_tag_by_category VALUES ('/a.jpg', ?, 'Suggested', NULL, 0, 1)`, fmt.Sprint("t", i))
	}
	if n := count() - before; n > 1 {
		t.Errorf("40 tags on one file made %d entries", n)
	}
	for i := 0; i < 1500; i++ {
		mustExec(t, db, `INSERT INTO media (path, mtime) VALUES (?, 1)`, fmt.Sprintf("/n%d.jpg", i))
	}
	for end := time.Now().Add(15 * time.Second); count() > 1000; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%d entries are still there", count())
		}
	}
	if !compareIndex(t, db, nil, "AND") {
		t.Error("not answered after the list was cut")
	}
}

// What the desktop viewer relies on: an answer from the index for its own
// library, and 409 for anything it should search itself.
func TestQueryForTheViewersLibrary(t *testing.T) {
	db, _ := indexedLibrary(t)
	mustExec(t, db, `INSERT INTO media (path, mtime) VALUES ('/a.jpg', 1), ('/b.jpg', 2)`)
	mustExec(t, db, `INSERT INTO media_tag_by_category VALUES ('/a.jpg', 'sky', 'Suggested', NULL, 0, 1)`)
	var file string
	if err := db.QueryRow(`SELECT file FROM pragma_database_list`).Scan(&file); err != nil {
		t.Fatal(err)
	}
	ask := func(library, kind, value string) (int, string) {
		rr := postJSON(lokiMediaQueryHandler(&Dependencies{DB: db}), map[string]any{
			"predicates": []Predicate{{Type: kind, Value: value}}, "mode": "LINE", "library": library})
		return rr.Code, strings.TrimSpace(rr.Body.String())
	}
	if code, _ := ask(file, "tag", "sky"); code != 409 {
		t.Errorf("before the index is ready: %d", code)
	}
	startLibraryIndex(db)
	waitForIndex(t, db)
	if code, body := ask(file, "tag", "sky"); code != 200 || body != `[{"path":"/a.jpg","mtimeMs":1,"tagLabel":"sky","timeStamp":0}]` {
		t.Errorf("own library: %d %s", code, body)
	}
	if code, _ := ask(file, "description", "x"); code != 409 {
		t.Errorf("not in the index: %d", code)
	}
	if code, _ := ask(filepath.Join(t.TempDir(), "other.sqlite"), "tag", "sky"); code != 409 {
		t.Errorf("another library: %d", code)
	}
	if code, body := ask("", "description", "x"); code != 200 || body != "[]" {
		t.Errorf("without a library: %d %s", code, body)
	}
}
