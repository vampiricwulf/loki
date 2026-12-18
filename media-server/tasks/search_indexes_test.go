package tasks

import (
	"database/sql"
	"slices"
	"sync"
	"testing"

	"github.com/stevecastle/shrike/jobqueue"
	"github.com/stevecastle/shrike/media"
	_ "modernc.org/sqlite"
)

func TestSearchIndexesJobBuildsThem(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	if err := media.InitializeSchema(db); err != nil {
		t.Fatal(err)
	}
	q := jobqueue.NewQueueWithDB(db)
	id, err := q.AddJob("", "search-indexes", nil, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	j, err := q.ClaimJob()
	if err != nil || j == nil {
		t.Fatalf("claim: %v %v", j, err)
	}
	if err := GetTasks()["search-indexes"].Fn(j, q, &sync.Mutex{}); err != nil {
		t.Fatal(err)
	}
	if got := q.GetJob(id).State; got != jobqueue.StateCompleted {
		t.Errorf("job state = %v", got)
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name IN ('idx_media_list', 'idx_mtbc_tag_files')`).Scan(&n); err != nil || n != 2 {
		t.Errorf("%d of 2 indexes (%v)", n, err)
	}
}

// Other jobs' writes fail while it has the database locked.
func TestSearchIndexesJobRunsAlone(t *testing.T) {
	if got := ResolveResources("search-indexes", nil, ""); !slices.Contains(got, jobqueue.Exclusive) {
		t.Errorf("resources = %v", got)
	}
}
