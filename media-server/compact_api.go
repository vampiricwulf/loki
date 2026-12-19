package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/stevecastle/shrike/jobqueue"
	"github.com/stevecastle/shrike/media"
	"github.com/stevecastle/shrike/renderer"
)

// -----------------------------------------------------------------------------
// Compact library (shared across all platform mains).
//
//   GET  /compact     the page
//   GET  /api/compact what can be done, and how far a conversion is
//   POST /api/compact {"action": "convert" | "restore" | "cancel" | "go-back" | "delete-old"}
//
// This isn't a job: the library has to be closed while it is converted, and the
// job queue lives in it. Until it is open again every other request gets a 503.
// -----------------------------------------------------------------------------

// libraryWork is the one conversion, or way back, that can be running.
type libraryWork struct {
	mu     sync.Mutex
	busy   bool
	cancel context.CancelFunc
	step   string
	number int
	of     int
	err    string
	done   string
	// lost is set when the library couldn't be opened again. There is nothing
	// to serve until the next start.
	lost bool
}

var compacting libraryWork

// libraryClosed tells whether the library is closed for a conversion.
func libraryClosed() bool {
	compacting.mu.Lock()
	defer compacting.mu.Unlock()
	return compacting.busy || compacting.lost
}

type compactStatus struct {
	Compact bool `json:"compact"`
	// Bytes the library takes, the one from before (or after going back, the
	// compact one that was set aside), and what is free beside them.
	LibraryBytes int64  `json:"libraryBytes"`
	OldBytes     int64  `json:"oldBytes"`
	FreeBytes    uint64 `json:"freeBytes"`
	// OriginalBytes is about what a compact library would take with the
	// original tables.
	OriginalBytes int64  `json:"originalBytes,omitempty"`
	CanGoBack     bool   `json:"canGoBack"`
	JobsRunning   bool   `json:"jobsRunning"`
	Running       bool   `json:"running"`
	Step          string `json:"step,omitempty"`
	StepNumber    int    `json:"stepNumber,omitempty"`
	StepCount     int    `json:"stepCount,omitempty"`
	// Closed: it couldn't be opened again, see Error.
	Closed bool   `json:"closed,omitempty"`
	Error  string `json:"error,omitempty"`
	Done   string `json:"done,omitempty"`
}

func libraryPath(db *sql.DB) (file string, err error) {
	err = db.QueryRow(`SELECT file FROM pragma_database_list WHERE name = 'main'`).Scan(&file)
	if err == nil && file == "" {
		err = errors.New("the library isn't a file")
	}
	return file, err
}

// jobsRunning counts a cancelled job until its task has stopped.
func jobsRunning(deps *Dependencies) bool {
	if currentRunners != nil && currentRunners.Busy() {
		return true
	}
	for _, j := range deps.Queue.GetJobs() {
		if j.State == jobqueue.StateInProgress {
			return true
		}
	}
	return false
}

func readCompactStatus(deps *Dependencies) (compactStatus, error) {
	var s compactStatus
	compacting.mu.Lock()
	s.Running, s.Step, s.StepNumber, s.StepCount = compacting.busy, compacting.step, compacting.number, compacting.of
	s.Error, s.Done, s.Closed = compacting.err, compacting.done, compacting.lost
	compacting.mu.Unlock()
	if s.Running || s.Closed {
		return s, nil // there is no library to ask
	}
	file, err := libraryPath(deps.DB)
	if err != nil {
		return s, err
	}
	if s.Compact, err = media.IsCompact(deps.DB); err != nil {
		return s, err
	}
	size := func(name string) int64 {
		info, err := os.Stat(name)
		if err != nil {
			return 0
		}
		return info.Size()
	}
	s.LibraryBytes = size(file)
	old := media.OldLibrary(file, s.Compact)
	s.OldBytes = size(old)
	s.CanGoBack = s.Compact && s.OldBytes > 0
	s.FreeBytes, _ = media.FreeSpace(file)
	s.JobsRunning = jobsRunning(deps)
	if s.Compact {
		if s.OriginalBytes, err = originalSize(deps.DB); err != nil {
			return s, err
		}
	}
	return s, nil
}

// originalSize is media.OriginalSize, which reads through every file and
// fingerprint, once for as long as a library is open. The page asks every ten
// seconds.
func originalSize(db *sql.DB) (int64, error) {
	estimate.mu.Lock()
	defer estimate.mu.Unlock()
	if estimate.db == db {
		return estimate.bytes, nil
	}
	n, err := media.OriginalSize(db)
	if err == nil {
		estimate.db, estimate.bytes = db, n
	}
	return n, err
}

var estimate struct {
	mu    sync.Mutex
	db    *sql.DB
	bytes int64
}

func compactHandler(deps *Dependencies) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
		case http.MethodPost:
			var req struct {
				Action string `json:"action"`
			}
			if err := readJSON(r, &req); err != nil {
				httpError(w, "bad request", http.StatusBadRequest)
				return
			}
			if code, err := compactAction(deps, req.Action); err != nil {
				httpError(w, err.Error(), code)
				return
			}
		default:
			httpError(w, "use GET or POST", http.StatusMethodNotAllowed)
			return
		}
		s, err := readCompactStatus(deps)
		if err != nil {
			httpError(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, s)
	}
}

func compactAction(deps *Dependencies, action string) (code int, err error) {
	if action == "cancel" {
		compacting.mu.Lock()
		defer compacting.mu.Unlock()
		if compacting.cancel == nil {
			return http.StatusConflict, errors.New("nothing is being converted")
		}
		compacting.cancel()
		return 0, nil
	}

	var work func(ctx context.Context, file string) error
	var done string
	progress := func(step string, number, of int) {
		compacting.mu.Lock()
		compacting.step, compacting.number, compacting.of = step, number, of
		compacting.mu.Unlock()
	}
	switch action {
	case "convert":
		done = "The library is compact now."
		work = func(ctx context.Context, file string) error { return media.ConvertLibrary(ctx, file, progress) }
	case "restore":
		done = "The library has the original layout again, with everything in it."
		work = func(ctx context.Context, file string) error { return media.RestoreLibrary(ctx, file, progress) }
	case "go-back":
		done = "The library is back as it was before it was converted."
		work = func(_ context.Context, file string) error { return media.GoBack(file) }
	case "delete-old":
	default:
		return http.StatusBadRequest, errors.New("unknown action")
	}

	// Reserved before looking: two requests can't both find it free.
	ctx, cancel := context.WithCancel(context.Background())
	compacting.mu.Lock()
	if compacting.busy || compacting.lost {
		compacting.mu.Unlock()
		cancel()
		return http.StatusConflict, errors.New("the library is closed")
	}
	compacting.busy, compacting.cancel, compacting.err, compacting.done = true, cancel, "", ""
	compacting.step, compacting.number, compacting.of = "Closing the library", 0, 0
	compacting.mu.Unlock()
	finish := func(err error, done string) {
		cancel()
		compacting.mu.Lock()
		defer compacting.mu.Unlock()
		compacting.busy, compacting.cancel, compacting.step = false, nil, ""
		switch {
		case errors.Is(err, errNotReopened):
			compacting.lost, compacting.err = true, err.Error()
		case errors.Is(err, context.Canceled):
			compacting.done = "Cancelled. The library is as it was."
		case err != nil:
			compacting.err = err.Error()
		default:
			compacting.done = done
		}
	}

	file, err := libraryPath(deps.DB)
	if err != nil {
		finish(nil, "")
		return http.StatusInternalServerError, err
	}
	// Known before the library is closed for nothing.
	compact, err := media.IsCompact(deps.DB)
	if err != nil {
		finish(nil, "")
		return http.StatusInternalServerError, err
	}
	if action == "convert" && compact {
		finish(nil, "")
		return http.StatusConflict, media.ErrAlreadyCompact
	}
	if (action == "go-back" || action == "restore") && !compact {
		finish(nil, "")
		return http.StatusConflict, media.ErrNotCompact
	}
	if action == "delete-old" {
		if err := os.Remove(media.OldLibrary(file, compact)); err != nil {
			finish(nil, "")
			return http.StatusInternalServerError, err
		}
		finish(nil, "Deleted.")
		return 0, nil
	}
	if _, err := os.Stat(media.OldLibrary(file, false)); action == "convert" && err == nil {
		finish(nil, "")
		return http.StatusConflict, errors.New("the compact library you went back from is still there: delete it first, or move it somewhere else")
	}
	if _, err := os.Stat(media.OldLibrary(file, true)); action == "restore" && err == nil {
		finish(nil, "")
		return http.StatusConflict, errors.New("the old library is still there: go back to it, or delete it first")
	}
	// The runners are asked last: from here on no job starts.
	if jobsRunning(deps) || currentRunners != nil && !currentRunners.TryStop() {
		finish(nil, "")
		return http.StatusConflict, errors.New("a job is running: wait for it, or pause or cancel it first")
	}
	go func() { finish(withLibraryClosed(ctx, deps, file, work), done) }()
	return 0, nil
}

// withLibraryClosed runs work on the closed library and opens it again,
// whether or not that went well.
func withLibraryClosed(ctx context.Context, deps *Dependencies, file string, work func(context.Context, string) error) error {
	log.Printf("Closing the library at %s", file)
	stopLibraryIndex()
	deps.Queue.Close()
	if err := deps.DB.Close(); err != nil {
		log.Printf("compact: closing the library: %v", err)
	}
	// Requests that were being answered, and the search indexes when the server
	// has just started, can keep reading for a while.
	for end := time.Now().Add(ownReadsWait); deps.DB.Stats().OpenConnections > 0 && time.Now().Before(end) && ctx.Err() == nil; {
		time.Sleep(50 * time.Millisecond)
	}
	err := ctx.Err()
	if err == nil && deps.DB.Stats().OpenConnections > 0 {
		err = errors.New("the server is still reading the library, try again in a few minutes")
	}
	for end := time.Now().Add(closeWait); err == nil; time.Sleep(200 * time.Millisecond) {
		if err = work(ctx, file); !errors.Is(err, media.ErrLibraryInUse) || time.Now().After(end) || ctx.Err() != nil {
			break
		}
		err = nil
	}
	if err != nil {
		log.Printf("compact: %v", err)
	}
	for try := 1; ; try++ {
		openErr := switchDatabaseFn(file)
		if openErr == nil {
			return err
		}
		log.Printf("compact: opening the library: %v", openErr)
		if try == 5 {
			return fmt.Errorf("%w (%v)", errNotReopened, openErr)
		}
		time.Sleep(reopenWait)
	}
}

var errNotReopened = errors.New("the library couldn't be opened again: restart the server")

var (
	// ownReadsWait is how long to wait for this server's own reads to end, and
	// closeWait for another program that is just closing.
	ownReadsWait = 2 * time.Minute
	closeWait    = 5 * time.Second
	reopenWait   = 2 * time.Second
)

// withLibraryGate answers for the library while it is closed.
func withLibraryGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if !libraryClosed() || p == "/compact" || p == "/api/compact" || p == "/health" || p == "/stream" || strings.HasPrefix(p, "/static/") {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Retry-After", "10")
		if r.Method == http.MethodGet && strings.Contains(r.Header.Get("Accept"), "text/html") {
			http.Redirect(w, r, "/compact", http.StatusFound)
			return
		}
		httpError(w, "the library is being converted, try again in a few minutes", http.StatusServiceUnavailable)
	})
}

func compactPageHandler(w http.ResponseWriter, r *http.Request) {
	if err := renderer.Templates().ExecuteTemplate(w, "compact", nil); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func registerCompactRoutes(mux *http.ServeMux, deps *Dependencies) {
	mux.HandleFunc("/compact", renderer.ApplyMiddlewares(compactPageHandler, renderer.RoleAdmin))
	mux.HandleFunc("/api/compact", renderer.ApplyMiddlewares(compactHandler(deps), renderer.RoleAdmin))
}
