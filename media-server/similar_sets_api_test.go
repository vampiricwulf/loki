package main

import (
	"context"
	"reflect"
	"testing"

	"github.com/stevecastle/shrike/media"
	"github.com/stevecastle/shrike/tasks"
)

func TestSimilarSetsAPI(t *testing.T) {
	db := newFacesTestDB(t)
	deps := &Dependencies{DB: db}
	model := tasks.ActiveEmbedModel().ID
	for p, v := range map[string][]float32{"a.png": {1, 0}, "b.png": {1, 0}, "c.png": {0, 1}} {
		if _, err := db.Exec(`INSERT INTO media (path) VALUES (?)`, p); err != nil {
			t.Fatal(err)
		}
		if err := media.UpsertEmbedding(db, p, model, v, 0); err != nil {
			t.Fatal(err)
		}
	}
	var before media.SimilarSetsView
	decodeJSON(t, dupReq(t, similarSetsHandler(deps), "GET", "/api/similar-sets", "", ""), &before)
	if before.RunAt != 0 || before.Sets == nil {
		t.Errorf("before a run: %+v", before)
	}
	if err := media.ReplaceSimilarSets(context.Background(), db, media.SimilarRun{Model: model, Threshold: 98, Sets: [][]string{{"a.png", "b.png"}}}); err != nil {
		t.Fatal(err)
	}
	var view media.SimilarSetsView
	decodeJSON(t, dupReq(t, similarSetsHandler(deps), "GET", "/api/similar-sets", "", ""), &view)
	if want := [][]string{{"a.png", "b.png"}}; !reflect.DeepEqual(view.Sets, want) || view.Threshold != 98 {
		t.Errorf("view = %+v", view)
	}

	var near struct{ Items []tasks.SimilarHit }
	decodeJSON(t, dupReq(t, similarNearHandler(deps), "GET", "/api/similar-sets/near?path=a.png&threshold=98", "", ""), &near)
	if len(near.Items) != 1 || near.Items[0].Path != "b.png" {
		t.Errorf("near a = %+v", near.Items)
	}
	decodeJSON(t, dupReq(t, similarNearHandler(deps), "GET", "/api/similar-sets/near?path=c.png", "", ""), &near)
	if near.Items == nil || len(near.Items) != 0 {
		t.Errorf("near c = %+v, want an empty list", near.Items)
	}
	for target, code := range map[string]int{"/x": 400, "/x?path=a.png&threshold=abc": 400, "/x?path=a.png&threshold=0": 400} {
		if rec := dupReq(t, similarNearHandler(deps), "GET", target, "", ""); rec.Code != code {
			t.Errorf("%s: %d, want %d", target, rec.Code, code)
		}
	}
	if rec := dupReq(t, similarSetsHandler(deps), "POST", "/api/similar-sets", "", "{}"); rec.Code != 405 {
		t.Errorf("POST = %d", rec.Code)
	}
}

// Files with one hash and size are copies; files without a hash never are.
func TestSimilarSetsAPINamesCopies(t *testing.T) {
	db := newFacesTestDB(t)
	deps := &Dependencies{DB: db}
	model := tasks.ActiveEmbedModel().ID
	type file struct {
		path string
		hash any
		size int
	}
	for _, f := range []file{{"a.png", "h", 5}, {"a2.png", "h", 5}, {"b.png", "h", 4}, {"c.png", nil, 3}, {"c2.png", nil, 3}, {"d.png", "", 2}, {"d2.png", "", 2}} {
		if _, err := db.Exec(`INSERT INTO media (path, hash, size) VALUES (?, ?, ?)`, f.path, f.hash, f.size); err != nil {
			t.Fatal(err)
		}
		if err := media.UpsertEmbedding(db, f.path, model, []float32{1, 0}, 0); err != nil {
			t.Fatal(err)
		}
	}
	if err := media.ReplaceSimilarSets(context.Background(), db, media.SimilarRun{Model: model, Threshold: 98,
		Sets: [][]string{{"a.png", "a2.png", "b.png", "c.png", "c2.png", "d.png", "d2.png"}}}); err != nil {
		t.Fatal(err)
	}
	var view media.SimilarSetsView
	decodeJSON(t, dupReq(t, similarSetsHandler(deps), "GET", "/api/similar-sets", "", ""), &view)
	if want := [][]int{{0, 0, 2, 3, 4, 5, 6}}; !reflect.DeepEqual(view.Copies, want) {
		t.Errorf("copies = %v of %v, want %v", view.Copies, view.Sets, want)
	}
	var near struct{ Items []similarNearItem }
	decodeJSON(t, dupReq(t, similarNearHandler(deps), "GET", "/api/similar-sets/near?path=a2.png", "", ""), &near)
	if len(near.Items) != 6 {
		t.Fatalf("near = %+v", near.Items)
	}
	for _, it := range near.Items {
		if want := map[string]string{"a.png": "a2.png"}[it.Path]; it.CopyOf != want {
			t.Errorf("%s is a copy of %q, want %q", it.Path, it.CopyOf, want)
		}
		// Every file here has the same scan, so all but the first match it.
		if it.MatchOf != "a2.png" {
			t.Errorf("%s matches %q, want a2.png", it.Path, it.MatchOf)
		}
	}
	// No job has recorded looks for these sets.
	if want := [][]int{{0, 1, 2, 3, 4, 5, 6}}; !reflect.DeepEqual(view.Matches, want) {
		t.Errorf("matches = %v, want %v", view.Matches, want)
	}
}

// The live lookup says how censored each file is, the one asked about too.
func TestSimilarSetsAPITellsCensorLevels(t *testing.T) {
	db := newFacesTestDB(t)
	deps := &Dependencies{DB: db}
	model := tasks.ActiveEmbedModel().ID
	for _, p := range []string{"clean.png", "barred.png"} {
		if _, err := db.Exec(`INSERT INTO media (path) VALUES (?)`, p); err != nil {
			t.Fatal(err)
		}
		if err := media.UpsertEmbedding(db, p, model, []float32{1, 0}, 0); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO media_tag_by_category (media_path, tag_label, category_label) VALUES ('barred.png', 'bar censor', 'Suggested')`); err != nil {
		t.Fatal(err)
	}
	for asked, want := range map[string][2]int{"clean.png": {0, 2}, "barred.png": {2, 0}} {
		var near struct {
			Censored *int
			Items    []struct{ Censored *int }
		}
		decodeJSON(t, dupReq(t, similarNearHandler(deps), "GET", "/api/similar-sets/near?path="+asked, "", ""), &near)
		if len(near.Items) != 1 || near.Censored == nil || near.Items[0].Censored == nil {
			t.Fatalf("near %s = %+v, want a level for it and for its one look-alike", asked, near)
		}
		if got := [2]int{*near.Censored, *near.Items[0].Censored}; got != want {
			t.Errorf("near %s: censored %v, want %v", asked, got, want)
		}
	}
}
