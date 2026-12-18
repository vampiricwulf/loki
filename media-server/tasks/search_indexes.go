package tasks

import (
	"fmt"
	"sync"

	"github.com/stevecastle/shrike/jobqueue"
	"github.com/stevecastle/shrike/media"
)

// searchIndexesTask builds the indexes library searches read from. Small
// libraries get them at start-up; on a big one the database can't be written
// to for a minute or more while they are built, so the user picks the moment
// and it runs alone (ResolveResources).
func searchIndexesTask(j *jobqueue.Job, q *jobqueue.Queue, mu *sync.Mutex) error {
	say := func(format string, args ...any) { q.PushJobStdout(j.ID, fmt.Sprintf(format, args...)) }
	say("Building the search indexes. On a large library this takes a few minutes, and edits made meanwhile can fail with \"database is locked\".")
	if err := media.EnsureSearchIndexes(j.Ctx, q.Db, say); err != nil {
		if j.Ctx.Err() != nil {
			say("Task was canceled")
			_ = q.CancelJob(j.ID)
			return j.Ctx.Err()
		}
		say("Error: %v", err)
		_ = q.ErrorJob(j.ID)
		return err
	}
	say("The search indexes are ready")
	q.CompleteJob(j.ID)
	return nil
}
