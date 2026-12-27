package main

import (
	"context"
	"database/sql"
	"sync"
	"testing"

	"github.com/stevecastle/shrike/media"
	"github.com/stevecastle/shrike/media/mediatest"
	"github.com/stevecastle/shrike/tasks"
)

// A compact library stores its vectors in half the space. The library's
// average and the axes over all of it read the stored bytes themselves.
func TestSemanticAnalysisOnBothLayouts(t *testing.T) {
	mediatest.BothLayouts(t, func(t *testing.T, db *sql.DB) {
		s := &semanticExplorer{db: db, mu: &sync.Mutex{}, encode: semanticFixture(t).encode}
		m := tasks.TextSearchModel()
		for i, p := range []string{"a.jpg", "b.jpg", "c.jpg", "d.jpg"} {
			if _, err := db.Exec("INSERT INTO media(path) VALUES(?)", p); err != nil {
				t.Fatal(err)
			}
			v := make([]float32, m.Dim)
			v[i%2] = 1
			if err := media.UpsertEmbedding(db, p, m.ID, v, 1); err != nil {
				t.Fatal(err)
			}
		}
		mean, n, err := s.libraryMean(context.Background(), m)
		if err != nil || n != 4 || mean[0] != 0.5 || mean[1] != 0.5 {
			t.Errorf("average of %d vectors starts %v, want 4 and 0.5 0.5 (%v)", n, mean[:2], err)
		}
		semanticRequest(t, s.axes, "/axes", `{"action":"add","left":"sea spray","right":"shore"}`, 200, nil)
		var got axisSummary
		semanticRequest(t, s.axisAnalysis, "/axis-analysis", `{"path":"a.jpg","scope":"library"}`, 200, &got)
		if got.Count != 4 || len(got.Axes) != 1 {
			t.Errorf("%d rows and %d axes, want 4 and 1", got.Count, len(got.Axes))
		}
	})
}
