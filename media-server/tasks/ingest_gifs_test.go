package tasks

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stevecastle/shrike/media/mediatest"
)

// oldGIF writes a GIF nobody is writing any more.
func oldGIF(t *testing.T, path string, data []byte) string {
	t.Helper()
	write(t, path, data)
	if err := os.Chtimes(path, time.Time{}, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	return path
}

// fakeOptimizer stands in for gif_optimizer: it cuts a file to 6000 bytes and
// marks it. It gives back the files it was asked for.
func fakeOptimizer(t *testing.T, fail ...string) *[]string {
	t.Helper()
	asked := &[]string{}
	oldFind, oldRun := findGIFOptimizer, runGIFOptimizer
	t.Cleanup(func() { findGIFOptimizer, runGIFOptimizer = oldFind, oldRun })
	findGIFOptimizer = func(context.Context) (string, error) { return "gif_optimizer", nil }
	runGIFOptimizer = func(_ context.Context, _ string, _ bool, paths []string, each func(gifResult)) error {
		var err error
		for _, p := range paths {
			*asked = append(*asked, filepath.Base(p))
			if slices.Contains(fail, filepath.Base(p)) {
				each(gifResult{Path: p, Outcome: "failed", Error: "no good"})
				err = errors.New("exit status 1")
				continue
			}
			data, rerr := os.ReadFile(p)
			if rerr != nil {
				t.Fatal(rerr)
			}
			replaceFile(t, p, gifBytes(data[len(data)-1], 6000, true))
			each(gifResult{Path: p, Outcome: "optimized"})
		}
		return err
	}
	return asked
}

func TestIngestOptimizesNewGIFsBeforeTheyAreHashed(t *testing.T) {
	mediatest.BothLayouts(t, func(t *testing.T, db *sql.DB) {
		asked := fakeOptimizer(t, "bad.gif")
		dir := t.TempDir()
		had := oldGIF(t, filepath.Join(dir, "had.gif"), gifBytes(9, 8000, false))
		ingest(t, db, dir)
		hadHash := entryOf(t, db, had).hash

		original := gifBytes(1, 9000, false)
		a := oldGIF(t, filepath.Join(dir, "a.gif"), original)
		a2 := oldGIF(t, filepath.Join(dir, "a2.gif"), original)
		bad := oldGIF(t, filepath.Join(dir, "bad.gif"), gifBytes(3, 9000, false))
		png := write(t, filepath.Join(dir, "c.png"), fileBytes(4, 5000))
		first, err := readHead(a)
		if err != nil {
			t.Fatal(err)
		}
		log, out := ingest(t, db, dir, "--link", "--optimize-gifs")

		// One of the two that are the same, and none the library had.
		slices.Sort(*asked)
		if len(*asked) != 2 || !strings.HasPrefix((*asked)[0], "a") || (*asked)[1] != "bad.gif" {
			t.Errorf("optimized %v", *asked)
		}
		now, err := readHead(a)
		if err != nil {
			t.Fatal(err)
		}
		if e := entryOf(t, db, a); e.hash != now || e.hash == first || e.size != 6000 || entryOf(t, db, a2).content != e.content || linkCount(t, a) != 2 {
			t.Errorf("a is %+v, a2 %+v, with %d names", e, entryOf(t, db, a2), linkCount(t, a))
		}
		if e := entryOf(t, db, bad); e.size != 9000 || e.content == 0 {
			t.Errorf("the one that failed is %+v, want it as it was", e)
		}
		if entryOf(t, db, png).content == 0 || entryOf(t, db, had).hash != hadHash {
			t.Error("another file was not added, or one the library had was touched")
		}
		if len(out) != 4 {
			t.Errorf("output %v", out)
		}
		if !strings.Contains(log, "Optimized 1 new GIF(s)") || !strings.Contains(log, "no good") {
			t.Errorf("log:\n%s", log)
		}

		// The same GIF downloaded again has the bytes it had at first.
		*asked = nil
		again := oldGIF(t, filepath.Join(dir, "again.gif"), original)
		ingest(t, db, dir, "--link", "--optimize-gifs")
		if len(*asked) != 0 || entryOf(t, db, again).content != entryOf(t, db, a).content || linkCount(t, a) != 3 {
			t.Errorf("asked %v; again is %+v, a has %d names", *asked, entryOf(t, db, again), linkCount(t, a))
		}
	})
}

// A copy of a GIF the library has as it came would no longer match it.
func TestIngestDoesNotOptimizeACopyOfAGIFInTheLibrary(t *testing.T) {
	db := mediatest.NewLibrary(t, false)
	asked := fakeOptimizer(t)
	dir := t.TempDir()
	a := oldGIF(t, filepath.Join(dir, "a.gif"), gifBytes(1, 9000, false))
	ingest(t, db, dir)
	b := oldGIF(t, filepath.Join(dir, "b.gif"), gifBytes(1, 9000, false))
	ingest(t, db, dir, "--link", "--optimize-gifs")
	if len(*asked) != 0 || entryOf(t, db, b).content != entryOf(t, db, a).content || linkCount(t, a) != 2 {
		t.Errorf("asked %v, b is %+v", *asked, entryOf(t, db, b))
	}
}

func TestIngestLeavesAGIFThatMayStillBeDownloadingForTheNextRun(t *testing.T) {
	db := mediatest.NewLibrary(t, false)
	asked := fakeOptimizer(t)
	dir := t.TempDir()
	a := write(t, filepath.Join(dir, "a.gif"), gifBytes(1, 9000, false))
	log, out := ingest(t, db, dir, "--optimize-gifs", "--tag=x:y")
	if len(*asked) != 0 || len(out) != 0 || inLibrary(t, db, a) || !strings.Contains(log, "1 GIF(s) were written") {
		t.Errorf("asked %v, output %v, log:\n%s", *asked, out, log)
	}
	oldGIF(t, a, gifBytes(1, 9000, false))
	ingest(t, db, dir, "--optimize-gifs")
	if entryOf(t, db, a).size != 6000 {
		t.Errorf("a is %+v", entryOf(t, db, a))
	}
}

// Added as they are, they would never be optimized.
func TestIngestLeavesGIFsOutWithoutTheOptimizer(t *testing.T) {
	db := mediatest.NewLibrary(t, false)
	fakeOptimizer(t)
	findGIFOptimizer = func(context.Context) (string, error) { return "", errors.New("it was not found") }
	dir := t.TempDir()
	a := oldGIF(t, filepath.Join(dir, "a.gif"), gifBytes(1, 9000, false))
	b := write(t, filepath.Join(dir, "b.png"), fileBytes(2, 5000))
	log, _ := ingest(t, db, dir, "--optimize-gifs")
	if inLibrary(t, db, a) || !inLibrary(t, db, b) || !strings.Contains(log, "it was not found") {
		t.Errorf("log:\n%s", log)
	}
}

// TestGIFOptimizerProgram is no test: the next one runs it as the program.
func TestGIFOptimizerProgram(t *testing.T) {
	if os.Getenv("FAKE_GIF_OPTIMIZER") == "" {
		t.Skip("only run by TestTheOptimizerIsCalledAsAgreed")
	}
	args := os.Args[slices.Index(os.Args, "--")+1:]
	if slices.Contains(args, "--version") {
		fmt.Println("gif_optimizer " + os.Getenv("FAKE_GIF_OPTIMIZER"))
		os.Exit(0)
	}
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		line, _ := json.Marshal(map[string]any{"type": "file", "path": in.Text(), "outcome": "kept", "error": strings.Join(args, " ")})
		fmt.Println(string(line))
	}
	fmt.Println(`{"type":"summary","files":2}`)
	os.Exit(1)
}

func TestTheOptimizerIsCalledAsAgreed(t *testing.T) {
	old := gifOptimizerCommand
	t.Cleanup(func() { gifOptimizerCommand = old })
	gifOptimizerCommand = func(exe string, args ...string) (string, []string) {
		return os.Args[0], append([]string{"-test.run=^TestGIFOptimizerProgram$", "--"}, args...)
	}
	for version, ok := range map[string]bool{"0.2.0": false, "0.3.0": true, "1.0.0": true, "nonsense": false} {
		t.Setenv("FAKE_GIF_OPTIMIZER", version)
		if err := checkGIFOptimizer(context.Background(), "x"); (err == nil) != ok {
			t.Errorf("version %s: %v", version, err)
		}
	}
	var got []gifResult
	paths := []string{`E:\a b\ü.gif`, "c.gif"}
	err := runGIFOptimizer(context.Background(), "x", true, paths, func(r gifResult) { got = append(got, r) })
	if err == nil {
		t.Error("the exit code was not passed on")
	}
	if len(got) != 2 || got[0].Path != paths[0] || got[1].Path != paths[1] || got[0].Error != "--replace --no-pause --json --files-from=- --lossy" {
		t.Errorf("got %+v", got)
	}
	// Without a file it would do the whole folder of its settings.
	got = nil
	if err := runGIFOptimizer(context.Background(), "x", false, nil, func(r gifResult) { got = append(got, r) }); err != nil || got != nil {
		t.Errorf("run without a file: %+v (%v)", got, err)
	}
}

// Windows lets a name hold half of a surrogate pair, which the program can't
// read from its list: it would refuse the whole list.
func TestAGIFWhoseNameIsNotTextIsNotGivenToTheOptimizer(t *testing.T) {
	db := mediatest.NewLibrary(t, false)
	asked := fakeOptimizer(t)
	dir := t.TempDir()
	odd := filepath.Join(dir, "odd\xed\xa0\x80.gif")
	if err := os.WriteFile(odd, gifBytes(1, 9000, false), 0o644); err != nil {
		t.Skip("no such name here:", err)
	}
	if err := os.Chtimes(odd, time.Time{}, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	oldGIF(t, filepath.Join(dir, "a.gif"), gifBytes(2, 9000, false))
	_, out := ingest(t, db, dir, "--optimize-gifs")
	if !slices.Equal(*asked, []string{"a.gif"}) || len(out) != 2 {
		t.Errorf("asked %q, output %q", *asked, out)
	}
}

// What is replaced by the time a job is stopped is recorded all the same, and
// nothing more is replaced once something can't be.
func TestAStoppedRunRecordsWhatWasOptimized(t *testing.T) {
	db := mediatest.NewLibrary(t, false)
	fakeOptimizer(t)
	work := runGIFOptimizer
	dir := t.TempDir()
	gif := func(name string, seed byte) scannedFile {
		return scannedFile{path: oldGIF(t, filepath.Join(dir, name), gifBytes(seed, 9000, false))}
	}
	remembered := func() (n int) {
		if err := db.QueryRow(`SELECT COUNT(*) FROM content_original`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	say := func(string, ...any) {}

	ctx, cancel := context.WithCancel(context.Background())
	runGIFOptimizer = func(c context.Context, exe string, lossy bool, paths []string, each func(gifResult)) error {
		cancel()
		work(context.Background(), exe, lossy, paths, each)
		return c.Err()
	}
	id := newIdentifier(db)
	if _, err := id.addNewGIFs(ctx, []scannedFile{gif("a.gif", 1)}, false, func(scannedFile) error { return nil }, say); !errors.Is(err, context.Canceled) || remembered() != 1 {
		t.Errorf("cancelled: %v, %d remembered", err, remembered())
	}

	broken := errors.New("disk full")
	runGIFOptimizer = func(c context.Context, exe string, lossy bool, paths []string, each func(gifResult)) error {
		for _, p := range paths {
			if c.Err() != nil {
				return c.Err()
			}
			work(c, exe, lossy, []string{p}, each)
		}
		return nil
	}
	b, c := gif("b.gif", 2), gif("c.gif", 3)
	_, err := id.addNewGIFs(context.Background(), []scannedFile{b, c}, false, func(scannedFile) error { return broken }, say)
	if st, serr := os.Stat(c.path); !errors.Is(err, broken) || serr != nil || st.Size() != 9000 {
		t.Errorf("after an error: %v, c is %v", err, st)
	}
}

func TestTheReasonTheOptimizerGives(t *testing.T) {
	for messages, want := range map[string]string{
		"Error: unknown option --x\nRun with --help to see the options.\n": "Error: unknown option --x",
		"GIF Optimizer - 1 path(s) given\nFatal error: no space\n":         "Fatal error: no space",
		"something else\nlast\n": "last",
		"":                       "",
	} {
		if got := reasonIn(messages); got != want {
			t.Errorf("%q: %q, want %q", messages, got, want)
		}
	}
}
