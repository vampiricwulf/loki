package tasks

import (
	"errors"
	"testing"

	"github.com/stevecastle/shrike/jobqueue"
)

// The two library-wide jobs can be asked for from Process, which queues them
// once its files are done: Speed Up Searches after Group Similar Files.
func TestProcessQueuesGroupingAndIndexesWhenAsked(t *testing.T) {
	queued := func(args ...string) map[string]*jobqueue.Job {
		db := setupItemOpsDB(t)
		q, j := newItemOpsJob(t, db, "process", append([]string{"--ops=hash"}, args...), writeTempMedia(t, db, 1)[0])
		if err := processTask(j, q, nil); err != nil {
			t.Fatal(err)
		}
		jobs := map[string]*jobqueue.Job{}
		for _, other := range q.GetJobs() {
			if other.ID != j.ID {
				jobs[other.Command] = &other
			}
		}
		return jobs
	}
	if jobs := queued(); len(jobs) != 0 {
		t.Errorf("queued %v without being asked", jobs)
	}
	jobs := queued("--group-similar", "--search-indexes")
	group, indexes := jobs["group-similar"], jobs["search-indexes"]
	if len(jobs) != 2 || group == nil || indexes == nil {
		t.Fatalf("queued %v", jobs)
	}
	if len(indexes.Dependencies) != 1 || indexes.Dependencies[0] != group.ID || len(group.Dependencies) != 0 {
		t.Errorf("Speed Up Searches waits for %v, Group Similar Files for %v", indexes.Dependencies, group.Dependencies)
	}
	if jobs := queued("--search-indexes"); len(jobs) != 1 || jobs["search-indexes"] == nil || len(jobs["search-indexes"].Dependencies) != 0 {
		t.Errorf("queued %v", jobs)
	}
}

// A run that did not finish queues nothing: its files are not done.
func TestProcessQueuesNothingWhenItFails(t *testing.T) {
	registerTestOp(t, "test-broken", func(op *ItemOp) {
		op.Prepare = func(*ItemRun) (*ItemProcessor, error) { return nil, errors.New("no model") }
	})
	db := setupItemOpsDB(t)
	q, j := newItemOpsJob(t, db, "process", []string{"--ops=test-broken", "--group-similar", "--search-indexes"}, writeTempMedia(t, db, 1)[0])
	if err := processTask(j, q, nil); err == nil {
		t.Fatal("the run did not fail")
	}
	for _, other := range q.GetJobs() {
		if other.ID != j.ID {
			t.Errorf("queued %s", other.Command)
		}
	}
}
