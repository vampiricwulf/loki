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
