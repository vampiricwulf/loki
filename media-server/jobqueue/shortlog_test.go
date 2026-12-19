package jobqueue

import (
	"fmt"
	"reflect"
	"testing"
)

func longLogJob(t *testing.T, q *Queue, lines int) string {
	t.Helper()
	id, err := q.AddJob("", "wait", nil, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.ClaimJob(); err != nil {
		t.Fatal(err)
	}
	for i := range lines {
		if err := q.PushJobStdout(id, fmt.Sprint("line ", i)); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

func TestFinishedJobKeepsBothEndsOfItsLog(t *testing.T) {
	q, db := openFileQueue(t)
	id := longLogJob(t, q, 2000)
	if err := q.RegisterOutputFiles(id, []string{"/a.jpg", "/b.jpg"}); err != nil {
		t.Fatal(err)
	}
	q.flushDirty(true)
	if n := len(q.GetJob(id).Stdout); n != 2000 {
		t.Errorf("while running: %d lines", n)
	}
	if err := q.CompleteJob(id); err != nil {
		t.Fatal(err)
	}
	check := func(job *Job, left int) {
		t.Helper()
		out := job.Stdout
		if len(out) != 1001 || out[0] != "line 0" || out[499] != "line 499" || out[500] != fmt.Sprintf("… %d lines left out …", left) {
			t.Fatalf("%d lines, middle %q", len(out), out[min(500, len(out)-1)])
		}
		if !reflect.DeepEqual(job.OutputFiles, []string{"/a.jpg", "/b.jpg"}) {
			t.Errorf("files: %v", job.OutputFiles)
		}
	}
	check(q.GetJob(id), 1000)
	if last := q.GetJob(id).Stdout[1000]; last != "line 1999" {
		t.Error(last)
	}
	check(NewQueueWithDB(db).GetJob(id), 1000)

	// A task that still says something after the job was cancelled.
	for i := range 10 {
		q.PushJobStdout(id, fmt.Sprint("late ", i))
	}
	q.flushDirty(true)
	check(q.GetJob(id), 1010)
	if last := q.GetJob(id).Stdout[1000]; last != "late 9" {
		t.Error(last)
	}
}

// Jobs without a file list hand their log to the next job.
func TestLogKeptWholeForAWaitingJob(t *testing.T) {
	q, db := openFileQueue(t)
	id := longLogJob(t, q, 2000)
	next, err := q.AddJob("", "wait", nil, "", []string{id})
	if err != nil {
		t.Fatal(err)
	}
	if err := q.CompleteJob(id); err != nil {
		t.Fatal(err)
	}
	if n := len(q.GetJob(id).Stdout); n != 2000 {
		t.Fatalf("%d lines left for the next job", n)
	}
	job, err := q.ClaimJob()
	if err != nil || job == nil || job.ID != next {
		t.Fatal(job, err)
	}
	if err := q.CompleteJob(next); err != nil {
		t.Fatal(err)
	}
	// It can be copied and run again, as long as it is in the list.
	if n := len(NewQueueWithDB(db).GetJob(id).Stdout); n != 2000 {
		t.Errorf("%d lines left to run the next job again", n)
	}
	if err := q.RemoveJob(next); err != nil {
		t.Fatal(err)
	}
	q.Close()

	// An older job is shortened when the server starts.
	again := NewQueueWithDB(db)
	if n := len(again.GetJob(id).Stdout); n != 1001 {
		t.Errorf("after a restart: %d lines", n)
	}
	again.flushDirty(true)
	var lines int
	if err := db.QueryRow(`SELECT json_array_length(stdout) FROM jobs WHERE id = ?`, id).Scan(&lines); err != nil || lines != 1001 {
		t.Errorf("stored: %d, %v", lines, err)
	}
}
