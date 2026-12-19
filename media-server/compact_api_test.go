package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stevecastle/shrike/dbqueue"
	"github.com/stevecastle/shrike/jobqueue"
	"github.com/stevecastle/shrike/media"
	"github.com/stevecastle/shrike/runners"
	"github.com/stevecastle/shrike/tasks"
)

// openedLibrary is a small library opened like the server's, and reopened by
// the conversion through switchDatabaseFn.
func openedLibrary(t *testing.T) (*Dependencies, string) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "lib.db")
	open := func() *sql.DB {
		db, err := dbqueue.Open(sqliteDSN(file))
		if err != nil {
			t.Fatal(err)
		}
		if err := media.InitializeSchema(db); err != nil {
			t.Fatal(err)
		}
		return db
	}
	db := open()
	d := &Dependencies{DB: db, Queue: jobqueue.NewQueueWithDB(db)}
	mustExec(t, db, `INSERT INTO media (path) VALUES ('/a.jpg')`)
	mustExec(t, db, `INSERT INTO media_tag_by_category VALUES ('/a.jpg', 'sky', 'Suggested', NULL, 0, 1)`)

	was, wait, runners := switchDatabaseFn, closeWait, currentRunners
	closeWait, reopenWait, currentRunners = 300*time.Millisecond, time.Millisecond, nil
	switchDatabaseFn = func(path string) error {
		d.DB = open()
		d.Queue = jobqueue.NewQueueWithDB(d.DB)
		return nil
	}
	t.Cleanup(func() {
		switchDatabaseFn, closeWait, currentRunners = was, wait, runners
		compacting.lost = false
		d.Queue.Close()
		d.DB.Close()
	})
	return d, file
}

func askCompact(t *testing.T, d *Dependencies, action string) (int, compactStatus, string) {
	t.Helper()
	req := httptest.NewRequest("GET", "/api/compact", nil)
	if action != "" {
		req = httptest.NewRequest("POST", "/api/compact", strings.NewReader(`{"action":"`+action+`"}`))
	}
	rec := httptest.NewRecorder()
	compactHandler(d)(rec, req)
	var s compactStatus
	body := rec.Body.String()
	if rec.Code == 200 {
		if err := json.Unmarshal([]byte(body), &s); err != nil {
			t.Fatal(err)
		}
	}
	return rec.Code, s, body
}

func waitForCompact(t *testing.T, d *Dependencies) compactStatus {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if _, s, _ := askCompact(t, d, ""); !s.Running {
			return s
		}
	}
	t.Fatal("never finished")
	return compactStatus{}
}

func TestCompactAndBackThroughTheAPI(t *testing.T) {
	d, file := openedLibrary(t)
	if code, s, _ := askCompact(t, d, ""); code != 200 || s.Compact || s.CanGoBack || s.Running || s.LibraryBytes == 0 || s.FreeBytes == 0 {
		t.Errorf("before: %d %+v", code, s)
	}
	for _, action := range []string{"cancel", "go-back"} {
		if code, _, _ := askCompact(t, d, action); code != 409 {
			t.Errorf("%s on an ordinary library: %d", action, code)
		}
	}
	if code, _, body := askCompact(t, d, "convert"); code != 200 {
		t.Fatal(code, body)
	}
	s := waitForCompact(t, d)
	if !s.Compact || !s.CanGoBack || s.OldBytes == 0 || s.Error != "" || s.Done == "" {
		t.Fatalf("after: %+v", s)
	}
	if n := countRows(t, d.DB, `SELECT COUNT(*) FROM media_tag_by_category`); n != 1 {
		t.Errorf("%d tags", n)
	}
	if code, _, _ := askCompact(t, d, "convert"); code != 409 {
		t.Errorf("converting it again: %d", code)
	}
	askCompact(t, d, "go-back")
	if s = waitForCompact(t, d); s.Compact || s.Error != "" || s.CanGoBack || s.OldBytes == 0 {
		t.Errorf("back: %+v", s)
	}
	if code, _, _ := askCompact(t, d, "convert"); code != 409 {
		t.Errorf("converting over the one that was left: %d", code)
	}
	if code, s, body := askCompact(t, d, "delete-old"); code != 200 || s.OldBytes != 0 {
		t.Errorf("delete: %d %s", code, body)
	}
	if left, _ := filepath.Glob(file + ".*"); len(left) != 0 {
		t.Errorf("left: %v", left)
	}
}

func countRows(t *testing.T, db *sql.DB, query string) (n int) {
	t.Helper()
	if err := db.QueryRow(query).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// The viewer has it open: the library is opened again as it was.
func TestCompactInUse(t *testing.T) {
	d, file := openedLibrary(t)
	viewer, err := sql.Open("sqlite", sqliteDSN(file))
	if err != nil {
		t.Fatal(err)
	}
	defer viewer.Close()
	countRows(t, viewer, `SELECT COUNT(*) FROM media`)
	askCompact(t, d, "convert")
	if s := waitForCompact(t, d); s.Compact || !strings.Contains(s.Error, "another program") {
		t.Errorf("%+v", s)
	}
	mustExec(t, d.DB, `INSERT INTO media (path) VALUES ('/b.jpg')`)
	if _, err := os.Stat(file + media.BackupSuffix); err == nil {
		t.Error("there is a backup")
	}
}

func TestCompactWaitsForJobs(t *testing.T) {
	d, _ := openedLibrary(t)
	if _, err := d.Queue.AddJob("", "wait", nil, "", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Queue.ClaimJob(); err != nil {
		t.Fatal(err)
	}
	if code, _, body := askCompact(t, d, "convert"); code != 409 || !strings.Contains(body, "job") {
		t.Errorf("%d %s", code, body)
	}
	if libraryClosed() {
		t.Error("still reserved")
	}
}

func TestLibraryGate(t *testing.T) {
	h := withLibraryGate(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	ask := func(path, accept string) int {
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("Accept", accept)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	if code := ask("/api/stats", ""); code != 204 {
		t.Errorf("open: %d", code)
	}
	compacting.mu.Lock()
	compacting.busy = true
	compacting.mu.Unlock()
	defer func() { compacting.busy = false }()
	for path, want := range map[string]int{"/api/stats": 503, "/api/compact": 204, "/static/styles.css": 204, "/api/compact/x": 503} {
		if code := ask(path, ""); code != want {
			t.Errorf("%s: %d, want %d", path, code, want)
		}
	}
	if code := ask("/media", "text/html"); code != 302 {
		t.Errorf("a page: %d", code)
	}
}

// The page keeps saying why, and nothing else is answered.
func TestCompactNotReopened(t *testing.T) {
	d, _ := openedLibrary(t)
	open, tries := switchDatabaseFn, 0
	switchDatabaseFn = func(string) error { tries++; return errors.New("no such luck") }
	askCompact(t, d, "convert")
	s := waitForCompact(t, d)
	if !s.Closed || !strings.Contains(s.Error, "no such luck") || tries != 5 || !libraryClosed() {
		t.Errorf("%+v after %d tries", s, tries)
	}
	if code, _, _ := askCompact(t, d, "convert"); code != 409 {
		t.Errorf("again: %d", code)
	}
	open("")
}

// A read that started before the library was closed is let finish.
func TestCompactWaitsForItsOwnReads(t *testing.T) {
	d, _ := openedLibrary(t)
	rows, err := d.DB.Query(`SELECT path FROM media`)
	if err != nil || !rows.Next() {
		t.Fatal(err)
	}
	askCompact(t, d, "convert")
	time.Sleep(500 * time.Millisecond)
	if _, s, _ := askCompact(t, d, ""); !s.Running {
		t.Errorf("didn't wait: %+v", s)
	}
	rows.Close()
	if s := waitForCompact(t, d); !s.Compact || s.Error != "" {
		t.Errorf("%+v", s)
	}
}

// A cancelled job counts as running until its task has stopped, and the job
// behind it doesn't start on a library that is being closed.
func TestCompactWithRunners(t *testing.T) {
	d, _ := openedLibrary(t)
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	var ran atomic.Int32
	tasks.RegisterTask("test-compact-slow", "Slow", nil, func(j *jobqueue.Job, q *jobqueue.Queue, _ *sync.Mutex) error {
		once.Do(func() { close(started) })
		<-release
		return j.Ctx.Err()
	})
	tasks.RegisterTask("test-compact-next", "Next", nil, func(j *jobqueue.Job, q *jobqueue.Queue, _ *sync.Mutex) error {
		ran.Add(1)
		return q.CompleteJob(j.ID)
	})
	currentRunners = runners.New(d.Queue)
	reopen := switchDatabaseFn
	ranClosed := int32(-1)
	switchDatabaseFn = func(path string) error {
		ranClosed = ran.Load()
		return reopen(path)
	}

	slow, err := d.Queue.AddJob("", "test-compact-slow", nil, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	<-started
	if err := d.Queue.CancelJob(slow); err != nil {
		t.Fatal(err)
	}
	if code, _, body := askCompact(t, d, "convert"); code != 409 || !strings.Contains(body, "job") {
		t.Fatalf("while the task was stopping: %d %s", code, body)
	}
	// The runners that were left alone still work.
	close(release)
	for currentRunners.Busy() {
		time.Sleep(time.Millisecond)
	}
	if _, err := d.Queue.AddJob("", "test-compact-next", nil, "", nil); err != nil {
		t.Fatal(err)
	}
	for ran.Load() == 0 || currentRunners.Busy() {
		time.Sleep(time.Millisecond)
	}

	// A job that is added when the runners have stopped waits for the next ones.
	if !currentRunners.TryStop() {
		t.Fatal("busy")
	}
	waiting, err := d.Queue.AddJob("", "test-compact-next", nil, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if code, _, body := askCompact(t, d, "convert"); code != 200 {
		t.Fatal(code, body)
	}
	if s := waitForCompact(t, d); !s.Compact || s.Error != "" {
		t.Fatalf("%+v", s)
	}
	if ranClosed != 1 {
		t.Errorf("%d jobs had run when the library was opened again", ranClosed)
	}
	if j := d.Queue.GetJob(waiting); j == nil || j.State != jobqueue.StatePending {
		t.Errorf("the waiting job: %+v", j)
	}
}

// Back to the original tables, with what was added while it was compact.
func TestRestoreLibrary(t *testing.T) {
	d, file := openedLibrary(t)
	if code, _, _ := askCompact(t, d, "restore"); code != 409 {
		t.Errorf("restoring a library that isn't compact: %d", code)
	}
	askCompact(t, d, "convert")
	if s := waitForCompact(t, d); !s.Compact || s.OriginalBytes == 0 {
		t.Fatalf("%+v", s)
	}
	mustExec(t, d.DB, `INSERT INTO media_tag_by_category (media_path, tag_label, category_label, time_stamp) VALUES ('/later.jpg', 'later', 'General', 0)`)
	// The library from before is the only other copy: it isn't overwritten.
	if code, _, body := askCompact(t, d, "restore"); code != 409 || !strings.Contains(body, "delete it first") {
		t.Errorf("with the old library still there: %d %s", code, body)
	}
	askCompact(t, d, "delete-old")
	if code, _, body := askCompact(t, d, "restore"); code != 200 {
		t.Fatal(code, body)
	}
	s := waitForCompact(t, d)
	if s.Compact || s.Error != "" || s.CanGoBack || s.OldBytes == 0 || s.OriginalBytes != 0 || s.StepNumber != s.StepCount {
		t.Errorf("%+v", s)
	}
	if n := countRows(t, d.DB, `SELECT COUNT(*) FROM media_tag_by_category`); n != 2 {
		t.Errorf("%d tags", n)
	}
	if n := countRows(t, d.DB, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'media_tag_by_category'`); n != 1 {
		t.Error("the tags aren't in a table")
	}
	// Opening it has no index left to build for them.
	const indexes = `SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND tbl_name = 'media_tag_by_category'`
	n := countRows(t, d.DB, indexes)
	if err := ensureIndexes(d.DB); err != nil || countRows(t, d.DB, indexes) != n || n != 4 {
		t.Errorf("%d indexes, then %d, %v", n, countRows(t, d.DB, indexes), err)
	}
	askCompact(t, d, "delete-old")
	if left, _ := filepath.Glob(file + ".*"); len(left) != 0 {
		t.Errorf("left: %v", left)
	}
}
