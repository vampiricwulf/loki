package media

import (
	"context"
	"database/sql"
	"reflect"
	"sort"
	"testing"

	_ "modernc.org/sqlite"
)

func similarDB(t *testing.T, sets ...[]string) *sql.DB {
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
	run := SimilarRun{Model: "m", Threshold: 98}
	for _, s := range sets {
		for _, p := range s {
			if _, err := db.Exec(`INSERT INTO media (path) VALUES (?)`, p); err != nil {
				t.Fatal(err)
			}
		}
		run.Sets = append(run.Sets, s)
	}
	if err := ReplaceSimilarSets(context.Background(), db, run); err != nil {
		t.Fatal(err)
	}
	return db
}

func setsOf(t *testing.T, db *sql.DB) [][]string {
	t.Helper()
	v, err := SimilarSets(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	return v.Sets
}

func TestSimilarSetsPutTheSharpestFirst(t *testing.T) {
	db := similarDB(t, []string{"unknown.png", "small.png", "long-name.png", "big-light.png", "big.png", "tall.png"})
	for p, f := range map[string][3]int{
		"small.png": {100, 100, 9000}, "long-name.png": {2000, 1000, 500}, "big.png": {2000, 1000, 500},
		"big-light.png": {2000, 1000, 400}, "tall.png": {1000, 2100, 10},
	} {
		if _, err := db.Exec(`UPDATE media SET width=?, height=?, size=? WHERE path=?`, f[0], f[1], f[2], p); err != nil {
			t.Fatal(err)
		}
	}
	want := [][]string{{"tall.png", "big.png", "long-name.png", "big-light.png", "small.png", "unknown.png"}}
	if got := setsOf(t, db); !reflect.DeepEqual(got, want) {
		t.Errorf("sets = %v, want %v", got, want)
	}
}

// The job forms a set around the file SimilarRanks puts first, and the set is
// listed as the file SimilarSets puts first: the same file, whatever decides.
func TestSimilarRanksAgreeWithTheOrderOfASet(t *testing.T) {
	files := []string{"unknown.png", "small.png", "long-name.png", "big-light.png", "big.png", "bih.png", "z.png", "tall.png", "covered.png", "steamy.png"}
	db := similarDB(t, files)
	for p, f := range map[string][3]int{
		"small.png": {100, 100, 9000}, "long-name.png": {2000, 1000, 500}, "big.png": {2000, 1000, 500}, "bih.png": {2000, 1000, 500}, "z.png": {2000, 1000, 500},
		"big-light.png": {2000, 1000, 400}, "tall.png": {1000, 2100, 10}, "covered.png": {9000, 9000, 9000}, "steamy.png": {9000, 9000, 9000},
	} {
		if _, err := db.Exec(`UPDATE media SET width=?, height=?, size=? WHERE path=?`, f[0], f[1], f[2], p); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO media_tag_by_category (media_path, tag_label, category_label) VALUES
		('covered.png', 'bar censor', 'Suggested'), ('steamy.png', 'steam censor', 'Suggested')`); err != nil {
		t.Fatal(err)
	}
	ranks, err := SimilarRanks(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	byRank := append([]string(nil), files...)
	sort.Slice(byRank, func(a, b int) bool { return ranks[byRank[a]] < ranks[byRank[b]] })
	want := []string{"tall.png", "z.png", "big.png", "bih.png", "long-name.png", "big-light.png", "small.png", "unknown.png", "steamy.png", "covered.png"}
	if got := setsOf(t, db); len(ranks) != len(files) || !reflect.DeepEqual(got, [][]string{want}) || !reflect.DeepEqual(byRank, want) {
		t.Errorf("the set is %v, by rank it is %v; want both %v", got, byRank, want)
	}
}

func TestSimilarSetsPutTheLeastCensoredFirst(t *testing.T) {
	// Larger files are more censored, so size alone would give the reverse.
	files := []struct {
		path string
		tags []string
	}{
		{"untagged", []string{"1girl"}},
		{"clean", []string{"uncensored", "censored text"}},
		{"steam", []string{"steam censor", "censored"}},
		{"disputed", []string{"uncensored", "censored", "mosaic censoring"}},
		{"plain", []string{"censored"}},
		{"mosaic", []string{"mosaic censoring", "convenient censoring"}},
	}
	var set []string
	for _, f := range files {
		set = append(set, f.path)
	}
	db := similarDB(t, set)
	for i, f := range files {
		if _, err := db.Exec(`UPDATE media SET width=100, height=?, size=1 WHERE path=?`, 100+i, f.path); err != nil {
			t.Fatal(err)
		}
		for _, tag := range f.tags {
			if _, err := db.Exec(`INSERT INTO media_tag_by_category (media_path, tag_label, category_label) VALUES (?, ?, 'Suggested')`, f.path, tag); err != nil {
				t.Fatal(err)
			}
		}
	}
	want := [][]string{{"clean", "untagged", "disputed", "steam", "mosaic", "plain"}}
	if got := setsOf(t, db); !reflect.DeepEqual(got, want) {
		t.Errorf("sets = %v, want %v", got, want)
	}
}

func TestSimilarSetsFollowRemovalsAndMoves(t *testing.T) {
	db := similarDB(t, []string{"a.png", "b.png"}, []string{"c.png", "d.png", "e.png"})
	ctx := context.Background()
	if _, err := RemoveItemsFromDB(ctx, db, []string{"a.png", "c.png"}); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := db.QueryRow(`SELECT COUNT(*) FROM similar_member WHERE media_path IN ('a.png','c.png')`).Scan(&left); err != nil || left != 0 {
		t.Errorf("%d rows left for removed files (%v)", left, err)
	}
	if _, err := MovePath(ctx, db, "d.png", "moved.png", MoveOptions{}); err != nil {
		t.Fatal(err)
	}
	if got, want := setsOf(t, db), [][]string{{"e.png", "moved.png"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("sets = %v, want %v", got, want)
	}
	// The desktop app deletes the media row without touching this table.
	if _, err := db.Exec(`DELETE FROM media WHERE path='e.png'`); err != nil {
		t.Fatal(err)
	}
	if got := setsOf(t, db); len(got) != 0 {
		t.Errorf("sets = %v, want none", got)
	}
}

func TestSimilarSetsBeforeTheFirstRun(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if err := InitializeSchema(db); err != nil {
		t.Fatal(err)
	}
	v, err := SimilarSets(context.Background(), db)
	if err != nil || v.RunAt != 0 || v.Sets == nil || len(v.Sets) != 0 {
		t.Errorf("view = %+v, %v", v, err)
	}
}

// An older desktop app deletes a file and leaves its row here. A file moved to
// that path takes the row over; the move must not fail on it.
func TestMovePathOntoAStaleSimilarRow(t *testing.T) {
	db := similarDB(t, []string{"a.png", "b.png"}, []string{"c.png", "d.png"})
	if _, err := db.Exec(`DELETE FROM media WHERE path='c.png'`); err != nil {
		t.Fatal(err)
	}
	if _, err := MovePath(context.Background(), db, "a.png", "c.png", MoveOptions{}); err != nil {
		t.Fatal(err)
	}
	if got, want := setsOf(t, db), [][]string{{"b.png", "c.png"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("sets = %v, want %v", got, want)
	}
}

// Two large files can start the same and end differently: the hash covers
// only the start. Once they are identified (content.go) the library knows.
func TestCopiesAreToldApartByTheWholeFile(t *testing.T) {
	paths := []string{"/a.png", "/b.png", "/c.png", "/d.png", "/e.png", "/f.png"}
	db := similarDB(t, paths)
	for _, stmt := range []string{
		`UPDATE media SET hash = 'h', size = 9000000`,
		// a and b are one content; c starts the same and is another; d has no
		// whole-file hash on record yet; e and f were never identified.
		`INSERT INTO content (id, size, head, whole) VALUES (1, 9000000, 'h', 'w1'), (2, 9000000, 'h', 'w2'), (3, 9000000, 'h', '')`,
		`UPDATE media SET content_id = 1 WHERE path IN ('/a.png', '/b.png')`,
		`UPDATE media SET content_id = 2 WHERE path = '/c.png'`,
		`UPDATE media SET content_id = 3 WHERE path = '/d.png'`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	view, err := SimilarSets(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	first := map[string]string{}
	for i, at := range view.Copies[0] {
		if at != i {
			first[view.Sets[0][i]] = view.Sets[0][at]
		}
	}
	// What isn't identified yet goes by hash and size, as before, and that
	// includes a content nobody read to the end.
	want := map[string]string{"/b.png": "/a.png", "/e.png": "/d.png", "/f.png": "/d.png"}
	if !reflect.DeepEqual(first, want) {
		t.Errorf("the stored sets name %v as copies, want %v", first, want)
	}
	live, err := CopyOf(context.Background(), db, paths)
	if err != nil || !reflect.DeepEqual(live, want) {
		t.Errorf("looked up live: %v (%v), want %v", live, err, want)
	}
}
