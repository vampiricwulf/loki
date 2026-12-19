package tasks

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stevecastle/shrike/fileid"
	"github.com/stevecastle/shrike/jobqueue"
)

// linkLibrary writes files, adds the ones named *.png to a library, and
// returns a function that runs the job and gives its log.
func linkLibrary(t *testing.T, files map[string]string) (string, func(wantErr bool, input string, args ...string) string) {
	t.Helper()
	dir := t.TempDir()
	if !fileid.CanLink(dir) {
		t.Skip("no hard links here")
	}
	q, j := newDedupeJob(t, nil, "")
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(name, ".png") {
			if _, err := q.Db.Exec(`INSERT INTO media (path) VALUES (?)`, p); err != nil {
				t.Fatal(err)
			}
		}
	}
	return dir, func(wantErr bool, input string, args ...string) string {
		t.Helper()
		run := *j
		run.Arguments, run.Input = args, input
		if strings.HasPrefix(input, "wired") {
			run.Input = strings.TrimPrefix(input, "wired")
			run.Bindings = []jobqueue.InputBinding{{From: "ingest"}}
		}
		before := len(q.GetJob(j.ID).Stdout)
		if err := hardlinkTask(&run, q, &sync.Mutex{}); (err != nil) != wantErr {
			t.Fatalf("err = %v", err)
		}
		return strings.Join(q.GetJob(j.ID).Stdout[before:], "\n")
	}
}

func sameDisk(t *testing.T, dir, a, b string) bool {
	t.Helper()
	x, err := fileid.Of(filepath.Join(dir, a))
	if err != nil {
		t.Fatal(err)
	}
	y, err := fileid.Of(filepath.Join(dir, b))
	if err != nil {
		t.Fatal(err)
	}
	return x.ID == y.ID
}

func wantLog(t *testing.T, log string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(log, p) {
			t.Errorf("log lacks %q:\n%s", p, log)
		}
	}
}

func TestHardlinkJoinsOnlyIdenticalLibraryFiles(t *testing.T) {
	long := strings.Repeat("x", 100_000)
	middle := long[:50_000] + "y" + long[50_001:]
	dir, run := linkLibrary(t, map[string]string{
		"a.png": long, "sub/b.png": long, "c.png": long,
		"middle.png":  middle, // both ends and the size agree
		"outside.jpg": long, "empty1.png": "", "empty2.png": "", "alone.png": "z",
	})
	old := time.Now().Add(-90 * 24 * time.Hour).Truncate(time.Second)
	if err := os.Chtimes(filepath.Join(dir, "c.png"), old, old); err != nil {
		t.Fatal(err)
	}

	wantLog(t, run(false, "", "--dry-run"), "Dry run: 2 file(s) in 1 group(s) would be linked, freeing 195.3 KB")
	if sameDisk(t, dir, "a.png", "c.png") {
		t.Fatal("the dry run linked")
	}
	wantLog(t, run(false, ""), "Done: 2 file(s) linked, 195.3 KB freed, 0 skipped")
	if !sameDisk(t, dir, "a.png", "sub/b.png") || !sameDisk(t, dir, "a.png", "c.png") {
		t.Error("identical files are not linked")
	}
	for _, other := range []string{"middle.png", "outside.jpg"} {
		if sameDisk(t, dir, "a.png", other) {
			t.Errorf("%s was linked", other)
		}
	}
	if sameDisk(t, dir, "empty1.png", "empty2.png") {
		t.Error("empty files were linked")
	}
	for name, want := range map[string]string{"a.png": long, "sub/b.png": long, "c.png": long, "middle.png": middle} {
		got, _ := os.ReadFile(filepath.Join(dir, name))
		if !bytes.Equal(got, []byte(want)) {
			t.Errorf("%s has other contents", name)
		}
	}
	if st, _ := os.Stat(filepath.Join(dir, "a.png")); !st.ModTime().Equal(old) {
		t.Errorf("date %v, want the oldest, %v", st.ModTime(), old)
	}
	left, _ := filepath.Glob(filepath.Join(dir, "*"+hardlinkSuffix))
	if len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
	wantLog(t, run(false, ""), "No identical files left to link")
}

func TestHardlinkChecksTheGivenFilesAgainstTheLibrary(t *testing.T) {
	files := map[string]string{"new/a.png": "one", "old/a.png": "one", "old/b.png": "two", "old/c.png": "two", "new2/x.png": "two"}
	dir, run := linkLibrary(t, files)
	pair := func() (bool, bool) {
		return sameDisk(t, dir, "new/a.png", "old/a.png"), sameDisk(t, dir, "old/b.png", "old/c.png")
	}

	// An ingest that found nothing must not turn into the whole library.
	wantLog(t, run(false, "wired"), "No files to check")
	if a, b := pair(); a || b {
		t.Fatal("linked with nothing to check")
	}
	run(false, "wired"+filepath.Join(dir, "new", "a.png"))
	if a, b := pair(); !a || b {
		t.Errorf("one file given: %v %v, want only its own copy linked", a, b)
	}
	// "new" is not the start of "new2".
	wantLog(t, run(false, "", "--target="+filepath.Join(dir, "new")), "Checking the 1 library file(s)")
	if _, b := pair(); b {
		t.Error("a folder took in another that starts with its name")
	}
	run(false, "", "--target="+filepath.Join(dir, "old"))
	if _, b := pair(); !b || !sameDisk(t, dir, "new2/x.png", "old/b.png") {
		t.Error("the folder's files were not linked to their copies")
	}
	run(true, "", "--target="+filepath.Join(dir, "none"))
}

func TestHardlinkLeavesWhatItCannotReplace(t *testing.T) {
	dir, run := linkLibrary(t, map[string]string{"a.png": "same", "b.png": "same", "locked.png": "same", "way.png": "same", "way.png" + hardlinkSuffix: "someone's"})
	locked := filepath.Join(dir, "locked.png")
	if err := os.Chmod(locked, 0o444); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(locked, 0o644)
	log := run(false, "")
	wantLog(t, log, "Skipping 1 read-only file(s)", "in the way", "1 file(s) linked, 4.0 B freed, 1 skipped")
	if !sameDisk(t, dir, "a.png", "b.png") || sameDisk(t, dir, "a.png", "locked.png") || sameDisk(t, dir, "a.png", "way.png") {
		t.Error("linked the wrong files")
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "way.png"+hardlinkSuffix)); string(got) != "someone's" {
		t.Error("another file was replaced")
	}

	// A link from a run that was cut off is.
	os.Remove(filepath.Join(dir, "way.png"+hardlinkSuffix))
	if err := os.Link(filepath.Join(dir, "a.png"), filepath.Join(dir, "way.png"+hardlinkSuffix)); err != nil {
		t.Fatal(err)
	}
	run(false, "")
	if !sameDisk(t, dir, "a.png", "way.png") {
		t.Error("a leftover link stopped the next run")
	}
	mustExist(t, filepath.Join(dir, "way.png"+hardlinkSuffix), false)
}

func TestHardlinkGoesOnWhenAFileIsInUse(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only Windows keeps an open file from being replaced")
	}
	dir, run := linkLibrary(t, map[string]string{"a.png": "same", "b.png": "same", "c.png": "same"})
	f, err := os.Open(filepath.Join(dir, "b.png"))
	if err != nil {
		t.Fatal(err)
	}
	log := run(false, "")
	f.Close()
	wantLog(t, log, "Skipped "+filepath.Join(dir, "b.png"), "1 file(s) linked")
	if got, _ := os.ReadFile(filepath.Join(dir, "b.png")); string(got) != "same" || sameDisk(t, dir, "a.png", "b.png") {
		t.Error("the open file changed")
	}
	left, _ := filepath.Glob(filepath.Join(dir, "*"+hardlinkSuffix))
	if len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestHardlinkStartsAnotherFileAtTheLinkLimit(t *testing.T) {
	files := map[string]string{}
	for _, n := range strings.Split("abcdefg", "") {
		files[n+".png"] = "same"
	}
	dir, run := linkLibrary(t, files)
	defer func() { osLink = os.Link }()
	osLink = func(from, to string) error {
		if i, err := fileid.Of(from); err == nil && i.Links >= 3 {
			return &os.LinkError{Op: "link", Old: from, New: to, Err: tooManyLinks}
		}
		return os.Link(from, to)
	}
	wantLog(t, run(false, ""), "Done: 4 file(s) linked, 16.0 B freed, 0 skipped")
	ids := map[fileid.ID]int{}
	for n := range files {
		i, err := fileid.Of(filepath.Join(dir, n))
		if err != nil {
			t.Fatal(err)
		}
		ids[i.ID]++
	}
	if len(ids) != 3 {
		t.Errorf("%d files on disk, want 3: %v", len(ids), ids)
	}
}

func TestHardlinkSkipsAFileThatChangedSinceItWasRead(t *testing.T) {
	dir, run := linkLibrary(t, map[string]string{"a.png": "same", "b.png": "same", "c.png": "same"})
	defer func() { osLink = os.Link }()
	osLink = func(from, to string) error {
		if err := os.WriteFile(filepath.Join(dir, "c.png"), []byte("edit"), 0o644); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(filepath.Join(dir, "c.png"), time.Time{}, time.Now().Add(time.Minute))
		return os.Link(from, to)
	}
	wantLog(t, run(false, ""), "it changed while the job ran", "1 file(s) linked")
	if got, _ := os.ReadFile(filepath.Join(dir, "c.png")); string(got) != "edit" {
		t.Errorf("c.png = %q, the edit is lost", got)
	}
}

// Space comes back only once no name is left that shows the old file.
func TestHardlinkCountsOnlySpaceThatIsFreed(t *testing.T) {
	dir, run := linkLibrary(t, map[string]string{"a.png": "same", "b.png": "same"})
	for _, n := range []string{"a", "b"} {
		if err := os.Link(filepath.Join(dir, n+".png"), filepath.Join(dir, n+".jpg")); err != nil {
			t.Fatal(err)
		}
	}
	wantLog(t, run(false, "", "--dry-run"), "1 file(s) in 1 group(s)", "freeing 0 B")
	wantLog(t, run(false, ""), "1 file(s) linked, 0 B freed")
}

func TestHardlinkStopsWhenCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	q, j := newDedupeJob(t, nil, "")
	j.Ctx = ctx
	if err := hardlinkTask(j, q, &sync.Mutex{}); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
}
