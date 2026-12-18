package main

import (
	"encoding/json"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/stevecastle/shrike/jobqueue"
)

func TestHealthReportsLineSearch(t *testing.T) {
	db := setupTestDB(t)
	defer db.Close()
	rec := httptest.NewRecorder()
	healthHandler(&Dependencies{DB: db, Queue: jobqueue.NewQueueWithDB(db)})(rec, httptest.NewRequest("GET", "/health", nil))
	var body struct {
		Features []string `json:"features"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("%v: %s", err, rec.Body)
	}
	if !slices.Contains(body.Features, "line-search") {
		t.Errorf("features = %v", body.Features)
	}
}
