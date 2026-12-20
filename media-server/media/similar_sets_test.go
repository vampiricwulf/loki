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
	// A viewer is told how censored each is, to leave some out of a slideshow.
	view, err := SimilarSets(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	if want := [][]int{{0, 0, 1, 1, 2, 2}}; !reflect.DeepEqual(view.Censored, want) {
		t.Errorf("censored = %v, want %v for %v", view.Censored, want, view.Sets)
	}
	levels, err := CensorLevels(context.Background(), db, []string{"plain", "clean", "steam", "gone"})
	if err != nil {
		t.Fatal(err)
	}
	// One that is not censored, or not there, is left out.
	if want := map[string]int{"plain": 2, "steam": 1}; !reflect.DeepEqual(levels, want) {
		t.Errorf("levels = %v, want %v", levels, want)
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

// pairsOf is the pairs of look-alikes in different sets that a view has: the
// file that names the other, then that other.
func pairsOf(t *testing.T, db *sql.DB) ([][2]string, SimilarNear) {
	t.Helper()
	v, err := SimilarSets(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	near := v.Near
	if len(near.IDs) != len(near.Paths) || len(near.Ranks) != len(near.Paths) || len(near.Lists) != len(near.Paths) {
		t.Fatalf("near = %+v: its lists differ in length", near)
	}
	pathOf := map[int]string{}
	for i, id := range near.IDs {
		pathOf[id] = near.Paths[i]
	}
	pairs := [][2]string{}
	for i, list := range near.Lists {
		for _, id := range list {
			if other, ok := pathOf[id]; ok {
				pairs = append(pairs, [2]string{near.Paths[i], other})
			}
		}
	}
	sort.Slice(pairs, func(a, b int) bool { return pairs[a][0]+pairs[a][1] < pairs[b][0]+pairs[b][1] })
	return pairs, near
}

// A run hands over the pairs of files that look alike and are in different
// sets, or in none. A viewer gets them back, with where each of those files
// stands in the order that puts a set's best file first: it lists the better
// file of a pair, as it does within a set.
func TestSimilarSetsKeepLookAlikesInOtherSets(t *testing.T) {
	db := similarDB(t, []string{"a1.png", "a2.png"}, []string{"b1.png", "b2.png"})
	ctx := context.Background()
	for _, stmt := range []string{
		`INSERT INTO media (path) VALUES ('alone.png'), ('other.png')`,
		`UPDATE media SET width = 10, height = 10, size = 5`,
		`UPDATE media SET width = 20 WHERE path IN ('alone.png', 'b2.png')`,
		`INSERT INTO media_tag_by_category (media_path, tag_label, category_label) VALUES ('alone.png', 'bar censor', 'Suggested')`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	run := SimilarRun{Model: "m", Threshold: 98,
		Sets: [][]string{{"a1.png", "a2.png"}, {"b1.png", "b2.png"}},
		Near: [][2]string{{"a2.png", "b2.png"}, {"alone.png", "b2.png"}, {"alone.png", "a2.png"}},
	}
	if err := ReplaceSimilarSets(ctx, db, run); err != nil {
		t.Fatal(err)
	}
	if got, want := setsOf(t, db), [][]string{{"a1.png", "a2.png"}, {"b2.png", "b1.png"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("sets = %v, want %v: a file in no set is in none", got, want)
	}
	pairs, near := pairsOf(t, db)
	if want := [][2]string{{"a2.png", "b2.png"}, {"alone.png", "a2.png"}, {"alone.png", "b2.png"}}; !reflect.DeepEqual(pairs, want) {
		t.Errorf("pairs = %v, want %v", pairs, want)
	}
	byRank := append([]string(nil), near.Paths...)
	rank := map[string]int{}
	for i, p := range near.Paths {
		rank[p] = near.Ranks[i]
	}
	sort.Slice(byRank, func(a, b int) bool { return rank[byRank[a]] < rank[byRank[b]] })
	// The largest uncovered one, the other uncovered one, the covered one.
	if want := []string{"b2.png", "a2.png", "alone.png"}; !reflect.DeepEqual(byRank, want) {
		t.Errorf("best first, the files with a look-alike elsewhere are %v, want %v", byRank, want)
	}
	for i, p := range near.Paths {
		if want := map[string]int{"alone.png": 2}[p]; near.Censored[i] != want {
			t.Errorf("%s is censored %d, want %d", p, near.Censored[i], want)
		}
	}

	// A file that moves keeps its pairs; one that goes takes them along.
	if _, err := MovePath(ctx, db, "a2.png", "moved.png", MoveOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := RemoveItemsFromDB(ctx, db, []string{"b2.png"}); err != nil {
		t.Fatal(err)
	}
	if pairs, _ := pairsOf(t, db); !reflect.DeepEqual(pairs, [][2]string{{"alone.png", "moved.png"}}) {
		t.Errorf("after a move and a removal the pairs are %v, want alone.png with moved.png", pairs)
	}
	// The next run starts over.
	run.Near = nil
	if err := ReplaceSimilarSets(ctx, db, run); err != nil {
		t.Fatal(err)
	}
	var rows int
	if err := db.QueryRow(`SELECT COUNT(*) FROM similar_member`).Scan(&rows); err != nil || rows != 4 {
		t.Errorf("%d rows after a run without pairs (%v), want the 4 files of its sets", rows, err)
	}
	if pairs, near := pairsOf(t, db); len(pairs) != 0 || len(near.Paths) != 0 {
		t.Errorf("after a run without pairs there are %v among %v", pairs, near.Paths)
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
	// A reader gets empty lists, not null.
	if n := v.Near; n.Paths == nil || n.IDs == nil || n.Ranks == nil || n.Lists == nil {
		t.Errorf("near = %+v, want empty lists", n)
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
