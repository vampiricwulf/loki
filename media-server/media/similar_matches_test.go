package media

import (
	"context"
	"math"
	"reflect"
	"testing"
)

// leaning is a unit vector whose cosine to (1,0,0) is cos, off along axis.
func leaning(cos float64, axis int) []float32 {
	v := make([]float32, 3)
	v[0] = float32(cos)
	v[axis] = float32(math.Sqrt(1 - cos*cos))
	return v
}

func TestSameLooks(t *testing.T) {
	paths := []string{"a.png", "a-resaved.jpg", "other.png", "chain.png", "unscanned.png", "one.gif", "two.GIF"}
	vecs := [][]float32{
		{1, 0, 0}, leaning(0.9999, 1), leaning(0.99, 1),
		// 0.9997 from a-resaved, further than that from a: one look all the same.
		leaning(0.9996, 1),
		nil,
		// A scan is one frame, so two animations with the same first frame
		// say nothing about the rest.
		{0, 0, 1}, {0, 0, 1},
	}
	got := SameLooks(paths, vecs, 0.9995)
	if want := []int{1, 1, 3, 1, 5, 6, 7}; !reflect.DeepEqual(got, want) {
		t.Errorf("looks = %v, want %v", got, want)
	}
}

func TestSimilarSetsMatches(t *testing.T) {
	set := []string{"big.png", "big-resaved.jpg", "small.png", "censored.png", "censored-small.png", "other.png", "old-run.png"}
	db := similarDB(t, set)
	for p, f := range map[string][2]int{"big.png": {2000, 7}, "big-resaved.jpg": {2000, 6}, "small.png": {500, 5},
		"censored.png": {2000, 4}, "censored-small.png": {500, 3}, "other.png": {400, 2}, "old-run.png": {300, 1}} {
		if _, err := db.Exec(`UPDATE media SET width=?, height=1, size=? WHERE path=?`, f[0], f[1], p); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{"censored.png", "censored-small.png"} {
		if _, err := db.Exec(`INSERT INTO media_tag_by_category (media_path, tag_label, category_label, time_stamp) VALUES (?, 'mosaic censoring', 'Suggested', 0)`, p); err != nil {
			t.Fatal(err)
		}
	}
	run := SimilarRun{Model: "m", Threshold: 98, Sets: [][]string{set},
		// The censored ones look like the rest to the scan: the tags tell them apart.
		Looks: [][]int{{1, 1, 1, 1, 1, 6, 0}}}
	if err := ReplaceSimilarSets(context.Background(), db, run); err != nil {
		t.Fatal(err)
	}
	v, err := SimilarSets(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	wantSets := [][]string{{"big.png", "big-resaved.jpg", "small.png", "other.png", "old-run.png", "censored.png", "censored-small.png"}}
	if !reflect.DeepEqual(v.Sets, wantSets) {
		t.Fatalf("sets = %v, want %v", v.Sets, wantSets)
	}
	// A run before looks were recorded stored none: such a file is like no other.
	if want := [][]int{{0, 0, 0, 3, 4, 5, 5}}; !reflect.DeepEqual(v.Matches, want) {
		t.Errorf("matches = %v, want %v", v.Matches, want)
	}
}

func TestMatchOf(t *testing.T) {
	db := similarDB(t)
	type file struct {
		path string
		hash any
		vec  []float32
		tag  string
	}
	files := []file{
		{"asked.png", "h1", []float32{1, 0, 0}, ""},
		{"resaved.jpg", "h2", leaning(0.9999, 1), ""},
		{"censored.png", "h3", leaning(0.9999, 2), "bar censor"},
		{"censored-copy.png", "h3", leaning(0.5, 2), "bar censor"},
		{"other.png", "h4", leaning(0.99, 1), ""},
		// A copy of other.png whose scan is of an earlier version of the file,
		// and which looks like nothing here.
		{"other-copy.png", "h4", leaning(0.2, 2), ""},
		{"unscanned.png", "h5", nil, ""},
	}
	var paths []string
	for _, f := range files {
		paths = append(paths, f.path)
		if _, err := db.Exec(`INSERT INTO media (path, hash, size) VALUES (?, ?, 9)`, f.path, f.hash); err != nil {
			t.Fatal(err)
		}
		if f.vec != nil {
			if err := UpsertEmbedding(db, f.path, "m", f.vec, 0); err != nil {
				t.Fatal(err)
			}
		}
		if f.tag != "" {
			if _, err := db.Exec(`INSERT INTO media_tag_by_category (media_path, tag_label, category_label, time_stamp) VALUES (?, ?, 'Suggested', 0)`, f.path, f.tag); err != nil {
				t.Fatal(err)
			}
		}
	}
	got, err := MatchOf(context.Background(), db, "m", paths, 0.9995)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"resaved.jpg": "asked.png", "censored-copy.png": "censored.png", "other-copy.png": "other.png"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("match of = %v, want %v", got, want)
	}
}
