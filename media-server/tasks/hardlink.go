package tasks

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/stevecastle/shrike/fileid"
	"github.com/stevecastle/shrike/jobqueue"
	"github.com/stevecastle/shrike/media"
)

// Storing identical library files once.
//
// "dedupe" deletes the extra copies and merges what the library knows about
// them. This job keeps every path and every library item and makes the paths
// hard links of one file, so nothing changes but the space they take. The
// library itself is not written to.
//
// The files given are checked against the whole library, so that a workflow
// can pass it the new files only: a whole library takes a minute or more to
// read through even when there is nothing left to link.
//
// The stored hash is no help here. It covers the first 3 MB, and is out of
// date for a file that another program has changed since.

var hardlinkOptions = []TaskOption{
	{Name: "target", Label: "Folder", Type: "string", Path: PathFolder,
		Description: "Check the library's files in this folder and its subfolders against the whole library. Leave empty to check the files or the search given, or the whole library without either"},
	{Name: "dry-run", Label: "Dry Run", Type: "bool",
		Description: "Report what would be linked and the space it would free, without changing any file"},
}

const (
	// hardlinkSample is how much of each end of a file is read before the
	// whole of it. The end tells files apart whose headers are alike.
	hardlinkSample = 4096
	// hardlinkSuffix marks a new link until it takes over the file's name.
	// It is no media extension, so an ingest passes over one left behind.
	hardlinkSuffix = ".loki-link"
	hardlinkLogMax = 40
)

// linkFile is one file on disk with the library paths that name it.
type linkFile struct {
	id      fileid.ID
	links   int // names it has on disk, in the library or not
	size    int64
	modTime time.Time
	paths   []string
	// wanted is whether the job was asked about one of the paths.
	wanted bool
	sample [sha256.Size]byte // of both ends
	sum    [sha256.Size]byte
	ok     bool
}

// osLink is os.Link; a test makes it fail.
var osLink = os.Link

func hardlinkTask(j *jobqueue.Job, q *jobqueue.Queue, mu *sync.Mutex) error {
	say := func(format string, args ...any) { q.PushJobStdout(j.ID, fmt.Sprintf(format, args...)) }
	err := hardlink(j.Ctx, j, q, say)
	if err == nil {
		q.CompleteJob(j.ID)
		return nil
	}
	if err == jobqueue.ErrPaused {
		return err
	}
	if j.Ctx.Err() != nil {
		say("Task was canceled; the files linked so far stay linked")
		_ = q.CancelJob(j.ID)
		return j.Ctx.Err()
	}
	say("Error: %v", err)
	_ = q.ErrorJob(j.ID)
	return err
}

func hardlink(ctx context.Context, j *jobqueue.Job, q *jobqueue.Queue, say func(string, ...any)) error {
	if q.Db == nil {
		return fmt.Errorf("database connection not available")
	}
	opts := ParseOptions(&jobqueue.Job{Arguments: dirTaskTokens(j)}, hardlinkOptions)
	dryRun, _ := opts["dry-run"].(bool)

	library, err := media.GetPathsByQuery(q.Db, "")
	if err != nil {
		return err
	}
	library = filterMediaPaths(library)
	wanted, err := hardlinkWanted(j, q, opts, library, say)
	if err != nil {
		return err
	}
	if wanted != nil && len(wanted) == 0 {
		say("No files to check")
		return nil
	}

	groups, err := identicalFiles(ctx, j, q, library, wanted, say)
	if err != nil {
		return err
	}
	if len(groups) == 0 {
		say("No identical files left to link")
		return nil
	}
	return linkGroups(ctx, j, q, groups, dryRun, say)
}

// hardlinkWanted is the set of library paths to check, by slashKey; nil stands
// for all of them.
func hardlinkWanted(j *jobqueue.Job, q *jobqueue.Queue, opts map[string]any, library []string, say func(string, ...any)) (map[string]bool, error) {
	if dir, _ := opts["target"].(string); strings.TrimSpace(dir) != "" {
		abs, err := filepath.Abs(strings.TrimSpace(dir))
		if err != nil {
			return nil, err
		}
		if st, err := os.Stat(abs); err != nil || !st.IsDir() {
			return nil, fmt.Errorf("not a directory: %s", abs)
		}
		under := strings.TrimSuffix(linkKey(abs), "/") + "/"
		wanted := map[string]bool{}
		for _, p := range library {
			if k := linkKey(p); strings.HasPrefix(k, under) {
				wanted[k] = true
			}
		}
		say("Checking the %d library file(s) in %s against the whole library", len(wanted), abs)
		return wanted, nil
	}

	given := false
	for _, b := range j.Bindings {
		given = given || b.To == ""
	}
	var paths []string
	if query, ok := extractQueryFromJob(j); ok {
		given = true
		var err error
		if paths, err = getMediaPathsByQueryFast(q.Db, query); err != nil {
			return nil, err
		}
	} else {
		for _, tok := range dirTaskTokens(j) {
			if !strings.HasPrefix(tok, "-") {
				paths, given = append(paths, tok), true
			}
		}
	}
	// Connected to a step that had no files, such as an ingest that found
	// nothing new: that is not a request for the whole library.
	if !given {
		say("Checking the whole library: %d file(s)", len(library))
		return nil, nil
	}
	wanted := make(map[string]bool, len(paths))
	for _, p := range paths {
		if !strings.HasPrefix(p, "s3://") {
			if abs, err := filepath.Abs(p); err == nil {
				p = abs
			}
		}
		wanted[linkKey(p)] = true
	}
	if len(wanted) > 0 {
		say("Checking %d file(s) against the whole library", len(wanted))
	}
	return wanted, nil
}

// linkKey is a path as the drive compares it.
func linkKey(p string) string {
	k := slashKey(filepath.Clean(p))
	if runtime.GOOS == "windows" {
		return strings.ToLower(k)
	}
	return k
}

// identicalFiles returns the groups of files with the same contents and drive,
// each with a wanted one. A file that already has several names is one file.
func identicalFiles(ctx context.Context, j *jobqueue.Job, q *jobqueue.Queue, library []string, wanted map[string]bool, say func(string, ...any)) ([][]*linkFile, error) {
	check := func() error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if q.PauseRequested(j.ID) {
			say("Paused - resume to start over with the files that are left")
			return jobqueue.ErrPaused
		}
		return nil
	}

	// By size: that takes no reading.
	sizes := make([]int64, len(library))
	const gone, readOnly = -1, -2
	missing, locked := 0, 0
	if err := inParallel(len(library), check, func(i int) {
		sizes[i] = gone
		if strings.HasPrefix(library[i], "s3://") {
			return
		}
		// Not through a symbolic link: replacing that would lose it.
		if st, err := os.Lstat(library[i]); err == nil && st.Mode().IsRegular() {
			sizes[i] = st.Size()
			// Its other names would become read-only with it.
			if st.Mode().Perm()&0o200 == 0 {
				sizes[i] = readOnly
			}
		}
	}); err != nil {
		return nil, err
	}
	type bucket struct {
		files  int
		wanted bool
	}
	bySize := map[int64]*bucket{}
	for i, p := range library {
		switch sizes[i] {
		case gone:
			missing++
		case readOnly:
			locked++
		}
		if sizes[i] <= 0 {
			continue
		}
		b := bySize[sizes[i]]
		if b == nil {
			b = &bucket{}
			bySize[sizes[i]] = b
		}
		b.files++
		b.wanted = b.wanted || wanted == nil || wanted[linkKey(p)]
	}
	if missing > 0 {
		say("Skipping %d item(s) that are not a file on a local drive, or not there now", missing)
	}
	if locked > 0 {
		say("Skipping %d read-only file(s)", locked)
	}
	var twins []string
	for i, p := range library {
		if b := bySize[sizes[i]]; b != nil && b.files > 1 && b.wanted {
			twins = append(twins, p)
		}
	}

	// By file: names that are linked already drop out here.
	found := make([]linkFile, len(twins))
	if err := inParallel(len(twins), check, func(i int) {
		info, err := fileid.Of(twins[i])
		if err != nil {
			return
		}
		st, err := os.Lstat(twins[i])
		if err != nil || !st.Mode().IsRegular() {
			return
		}
		found[i] = linkFile{id: info.ID, links: info.Links, size: st.Size(), modTime: st.ModTime(), ok: true}
	}); err != nil {
		return nil, err
	}
	byID := map[fileid.ID]*linkFile{}
	var files []*linkFile
	for i, p := range twins {
		if !found[i].ok {
			continue
		}
		f := byID[found[i].id]
		if f == nil {
			f = &found[i]
			byID[f.id] = f
			files = append(files, f)
		}
		f.paths = append(f.paths, p)
		f.wanted = f.wanted || wanted == nil || wanted[linkKey(p)]
	}

	// By both ends, then by every byte.
	type start struct {
		volume uint64
		size   int64
		sample [sha256.Size]byte
	}
	files = flatten(sameFiles(files, func(f *linkFile) any { return [2]uint64{f.id.Volume, uint64(f.size)} }))
	if err := inParallel(len(files), check, func(i int) { files[i].ok = files[i].readSample() == nil }); err != nil {
		return nil, err
	}
	files = flatten(sameFiles(files, func(f *linkFile) any { return start{f.id.Volume, f.size, f.sample} }))
	if len(files) > 0 {
		say("Reading %d file(s) that look alike, %s", len(files), media.FormatBytes(totalSize(files)))
	}
	var done sync.Mutex
	n := 0
	if err := inParallel(len(files), check, func(i int) {
		files[i].ok = files[i].readAll(ctx) == nil
		done.Lock()
		n++
		_ = q.SetJobProgress(j.ID, n, len(files))
		done.Unlock()
	}); err != nil {
		return nil, err
	}
	type whole struct {
		volume uint64
		size   int64
		sum    [sha256.Size]byte
	}
	return sameFiles(files, func(f *linkFile) any { return whole{f.id.Volume, f.size, f.sum} }), nil
}

// sameFiles groups the files by key and keeps the groups of two or more with a
// wanted one, in the order they came in. Files that couldn't be read are left out.
func sameFiles(files []*linkFile, key func(*linkFile) any) [][]*linkFile {
	at := map[any]int{}
	var all [][]*linkFile
	for _, f := range files {
		if !f.ok {
			continue
		}
		k := key(f)
		i, seen := at[k]
		if !seen {
			i = len(all)
			at[k] = i
			all = append(all, nil)
		}
		all[i] = append(all[i], f)
	}
	var out [][]*linkFile
	for _, g := range all {
		asked := false
		for _, f := range g {
			asked = asked || f.wanted
		}
		if len(g) > 1 && asked {
			out = append(out, g)
		}
	}
	return out
}

func flatten(groups [][]*linkFile) []*linkFile {
	var out []*linkFile
	for _, g := range groups {
		out = append(out, g...)
	}
	return out
}

func totalSize(files []*linkFile) int64 {
	var n int64
	for _, f := range files {
		n += f.size
	}
	return n
}

func (f *linkFile) readSample() error {
	h, err := os.Open(f.paths[0])
	if err != nil {
		return err
	}
	defer h.Close()
	var ends [2 * hardlinkSample]byte
	if _, err := io.ReadFull(h, ends[:min(f.size, int64(len(ends)))]); err != nil {
		return err
	}
	if f.size > int64(len(ends)) {
		if _, err := h.ReadAt(ends[hardlinkSample:], f.size-hardlinkSample); err != nil {
			return err
		}
	}
	f.sample = sha256.Sum256(ends[:])
	return nil
}

func (f *linkFile) readAll(ctx context.Context) error {
	h, err := os.Open(f.paths[0])
	if err != nil {
		return err
	}
	defer h.Close()
	sum := sha256.New()
	buf := make([]byte, 1<<20)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := h.Read(buf)
		sum.Write(buf[:n])
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	copy(f.sum[:], sum.Sum(nil))
	return nil
}

// unchanged is whether path is still the file that was read.
func (f *linkFile) unchanged(path string) bool {
	info, err := fileid.Of(path)
	if err != nil || info.ID != f.id {
		return false
	}
	st, err := os.Lstat(path)
	return err == nil && st.Mode().IsRegular() && st.Size() == f.size && st.ModTime().Equal(f.modTime)
}

func linkGroups(ctx context.Context, j *jobqueue.Job, q *jobqueue.Queue, groups [][]*linkFile, dryRun bool, say func(string, ...any)) error {
	canLink := map[uint64]bool{}
	logged, linked, skipped, unsupported := 0, 0, 0, 0
	var freed int64
	// Every group can have its own line only on a small run.
	log := func(format string, args ...any) {
		if logged++; logged <= hardlinkLogMax {
			say(format, args...)
		} else if logged == hardlinkLogMax+1 {
			say("... (the rest is only counted)")
		}
	}
	_ = q.SetJobProgress(j.ID, 0, len(groups))
	for i, g := range groups {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if q.PauseRequested(j.ID) {
			say("Paused at group %d/%d - resume to continue", i, len(groups))
			return jobqueue.ErrPaused
		}
		_ = q.SetJobProgress(j.ID, i, len(groups))

		volume := g[0].id.Volume
		can, known := canLink[volume]
		if !known {
			can = fileid.CanLink(g[0].paths[0])
			canLink[volume] = can
		}
		if !can {
			unsupported += len(g) - 1
			continue
		}
		// The file with the most names stays: that replaces the fewest.
		sort.SliceStable(g, func(a, b int) bool { return g[a].links > g[b].links })
		keep, names, oldest := g[0], 0, g[0].modTime
		for _, f := range g[1:] {
			replaced := 0
			for n, p := range f.paths {
				if dryRun {
					replaced++
					continue
				}
				if !f.unchanged(p) || !keep.unchanged(keep.paths[0]) {
					skipped++
					log("Skipped %s: it changed while the job ran", p)
					continue
				}
				err := linkOver(keep.paths[0], p)
				if err != nil && fileid.IsTooMany(err) {
					// This one starts the next file instead.
					keep.finish(oldest)
					f.paths = f.paths[n:]
					keep, oldest = f, f.modTime
					break
				}
				if err != nil {
					skipped++
					log("Skipped %s: %v", p, err)
					continue
				}
				replaced++
			}
			names += replaced
			// Names outside the library still hold the old file.
			if replaced == f.links {
				freed += f.size
			}
			if replaced > 0 && f.modTime.Before(oldest) {
				oldest = f.modTime
			}
		}
		linked += names
		if !dryRun {
			keep.finish(oldest)
		}
		if names > 0 {
			verb := "Linked"
			if dryRun {
				verb = "Would link"
			}
			log("%s %d file(s) to %s", verb, names, keep.paths[0])
		}
	}
	_ = q.SetJobProgress(j.ID, len(groups), len(groups))
	if unsupported > 0 {
		say("Left alone: %d file(s) on drives without hard links", unsupported)
	}
	if dryRun {
		say("Dry run: %d file(s) in %d group(s) would be linked, freeing %s. No file was changed", linked, len(groups), media.FormatBytes(freed))
		return nil
	}
	say("Done: %d file(s) linked, %s freed, %d skipped", linked, media.FormatBytes(freed), skipped)
	return nil
}

// finish gives the file the oldest date of the copies it now stands for. A
// download of something old must not make the old one look new.
func (f *linkFile) finish(oldest time.Time) {
	if oldest.Before(f.modTime) && os.Chtimes(f.paths[0], time.Time{}, oldest) == nil {
		f.modTime = oldest
	}
}

// linkOver makes path another name of keep. The new name is complete before it
// takes the place of the old file, so there is always a file at path.
func linkOver(keep, path string) error {
	tmp := path + hardlinkSuffix
	if st, err := os.Lstat(tmp); err == nil {
		// From a run that was cut off; anything else with that name stays.
		if a, err := os.Lstat(keep); err != nil || !os.SameFile(a, st) {
			return fmt.Errorf("%s is in the way", tmp)
		}
		if err := os.Remove(tmp); err != nil {
			return err
		}
	}
	if err := osLink(keep, tmp); err != nil {
		return err
	}
	// Windows refuses while a virus scanner or the search index looks at the
	// file, which is over in a moment. A file that is in use stays as it is.
	var err error
	for range 4 {
		if err = os.Rename(tmp, path); err == nil {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	os.Remove(tmp)
	return err
}

// inParallel calls do for 0 to n-1 from a few goroutines, with check between
// batches of them.
func inParallel(n int, check func() error, do func(int)) error {
	const batch = 256
	for from := 0; from < n; from += batch {
		if err := check(); err != nil {
			return err
		}
		to := min(from+batch, n)
		next := make(chan int, to-from)
		for i := from; i < to; i++ {
			next <- i
		}
		close(next)
		var wg sync.WaitGroup
		for range min(8, max(2, runtime.NumCPU()/2)) {
			wg.Go(func() {
				for i := range next {
					do(i)
				}
			})
		}
		wg.Wait()
	}
	return check()
}
