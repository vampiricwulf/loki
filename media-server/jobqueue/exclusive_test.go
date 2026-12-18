package jobqueue

import (
	"testing"
)

func withExclusiveResolver(t *testing.T) {
	t.Helper()
	SetHostResolver(func(command, _ string) string { return "host-" + command })
	SetResourceResolver(func(command string, _ []string, _ string) []string {
		if command == "alone" {
			return []string{Exclusive}
		}
		return nil
	})
	t.Cleanup(func() { SetHostResolver(nil); SetResourceResolver(nil) })
}

func mustClaim(t *testing.T, q *Queue, want string) {
	t.Helper()
	j, err := q.ClaimJob()
	got := ""
	if j != nil {
		got = j.ID
	}
	if err != nil || got != want {
		t.Fatalf("claimed %q (%v), want %q", got, err, want)
	}
}

func drainSignals(q *Queue) (n int) {
	for {
		select {
		case <-q.Signal:
			n++
		default:
			return n
		}
	}
}

func TestExclusiveJobRunsAlone(t *testing.T) {
	withExclusiveResolver(t)
	q := newTestQueue(t)
	a, _ := q.AddJob("", "a", nil, "", nil)
	alone, _ := q.AddJob("", "alone", nil, "", nil)
	b, _ := q.AddJob("", "b", nil, "", nil)
	mustClaim(t, q, a)
	mustClaim(t, q, b) // the exclusive job waits; others needn't
	mustClaim(t, q, "")
	_ = q.CompleteJob(a)
	mustClaim(t, q, "")
	_ = q.CompleteJob(b)
	mustClaim(t, q, alone)
	_, _ = q.AddJob("", "c", nil, "", nil)
	_, _ = q.AddJob("", "d", nil, "", nil)
	mustClaim(t, q, "")
	drainSignals(q)
	_ = q.CompleteJob(alone)
	// The runner claims one job per signal, and c's and d's are spent.
	if n := drainSignals(q); n < 2 {
		t.Errorf("%d wake-ups for 2 waiting jobs", n)
	}
}

func TestExclusiveJobHoldsSavesUntilItEnds(t *testing.T) {
	for _, end := range []string{"complete", "cancel"} {
		t.Run(end, func(t *testing.T) {
			withExclusiveResolver(t)
			q := newTestQueue(t)
			q.Db.SetMaxOpenConns(1)
			done, _ := q.AddJob("", "a", nil, "", nil)
			gone, _ := q.AddJob("", "b", nil, "", nil)
			mustClaim(t, q, done)
			_ = q.CompleteJob(done)
			mustClaim(t, q, gone)
			_ = q.CompleteJob(gone)
			alone, _ := q.AddJob("", "alone", nil, "", nil)
			mustClaim(t, q, alone)

			// A failing trigger stands in for the locked database.
			for _, op := range []string{"INSERT", "DELETE", "UPDATE"} {
				if _, err := q.Db.Exec(`CREATE TRIGGER no_` + op + ` BEFORE ` + op + ` ON jobs BEGIN SELECT RAISE(ABORT, 'locked'); END`); err != nil {
					t.Fatal(err)
				}
			}
			added, _ := q.AddJob("", "c", nil, "", nil)
			_ = q.SetJobProgress(alone, 1, 2)
			_ = q.RemoveJob(gone)
			if _, err := q.ClearFinishedJobs(); err != nil {
				t.Fatal(err)
			}
			q.flushDirty(false)
			for _, op := range []string{"INSERT", "DELETE", "UPDATE"} {
				if _, err := q.Db.Exec(`DROP TRIGGER no_` + op); err != nil {
					t.Fatal(err)
				}
			}
			want := StateCompleted
			if end == "complete" {
				_ = q.CompleteJob(alone)
			} else {
				want = StateCancelled
				_ = q.CancelJob(alone)
				q.ReleaseCancelled(alone)
			}
			q.flushDirty(false)

			got := map[string]JobState{}
			rows, err := q.Db.Query(`SELECT id, state FROM jobs`)
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			for rows.Next() {
				var id string
				var s int
				_ = rows.Scan(&id, &s)
				got[id] = JobState(s)
			}
			if len(got) != 2 || got[alone] != want || got[added] != StatePending {
				t.Errorf("saved jobs = %v", got)
			}
		})
	}
}
