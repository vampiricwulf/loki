package tasks

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/stevecastle/shrike/appconfig"
	"github.com/stevecastle/shrike/fileid"
	"github.com/stevecastle/shrike/media"
	"github.com/stevecastle/shrike/platform"
)

// Optimizing new GIFs.
//
// Ingest can have gif_optimizer, a program of its own, write a new GIF
// smaller before the GIF is hashed, so that the hash it gets is the one it
// keeps. Only files that are new to the library are given to it.

const (
	// gifSettled is how long ago a GIF must have been written. One that is
	// still being downloaded looks cut off, and the optimizer would drop its
	// last frame for good.
	gifSettled = 2 * time.Minute
	// gifsAtOnce is how many GIFs one run of the program gets.
	gifsAtOnce = 200
)

// gifOptimizerNeeds is the first version with --json, --files-from and
// --version.
var gifOptimizerNeeds = [3]int{0, 3, 0}

// gifResult is what the program says about one file.
type gifResult struct {
	Type     string `json:"type"`
	Path     string `json:"path"`
	Outcome  string `json:"outcome"`
	Repaired bool   `json:"repaired"`
	Error    string `json:"error"`
}

// Variables, so that a test can stand in for the program.
var (
	gifOptimizerCommand = func(exe string, args ...string) (string, []string) { return exe, args }
	findGIFOptimizer    = lookUpGIFOptimizer
	runGIFOptimizer     = callGIFOptimizer
)

// lookUpGIFOptimizer finds the program: the one in the settings, or on PATH.
func lookUpGIFOptimizer(ctx context.Context) (string, error) {
	exe := strings.TrimSpace(appconfig.Get().GIFOptimizerPath)
	if exe == "" {
		found, err := exec.LookPath("gif_optimizer")
		if err != nil {
			return "", errors.New("gif_optimizer was not found. Set where it is under GIF optimizer on the Config page")
		}
		exe = found
	}
	return exe, checkGIFOptimizer(ctx, exe)
}

var versionNumber = regexp.MustCompile(`^gif_optimizer (\d+)\.(\d+)\.(\d+)`)

func gifOptimizerProcess(ctx context.Context, exe string, args ...string) *exec.Cmd {
	exe, args = gifOptimizerCommand(exe, args...)
	cmd := exec.CommandContext(ctx, exe, args...)
	platform.HideSubprocessWindow(cmd)
	if runtime.GOOS == "windows" {
		// With the gifsicle it may be running.
		cmd.Cancel = func() error {
			kill := exec.Command("taskkill", "/F", "/T", "/PID", strconv.Itoa(cmd.Process.Pid))
			platform.HideSubprocessWindow(kill)
			if kill.Run() != nil {
				return cmd.Process.Kill()
			}
			return nil
		}
	}
	cmd.WaitDelay = 5 * time.Second
	return cmd
}

// checkGIFOptimizer makes sure the program knows the options used here. One
// that doesn't know --version is too old, and waits for a key without
// --no-pause.
func checkGIFOptimizer(ctx context.Context, exe string) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := gifOptimizerProcess(ctx, exe, "--version", "--no-pause").Output()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		return fmt.Errorf("%s can't be run: %w", exe, err)
	}
	needs := fmt.Sprintf("%d.%d.%d", gifOptimizerNeeds[0], gifOptimizerNeeds[1], gifOptimizerNeeds[2])
	m := versionNumber.FindSubmatch(out)
	if err != nil || m == nil {
		return fmt.Errorf("%s is too old: version %s or later is needed", exe, needs)
	}
	for i, need := range gifOptimizerNeeds {
		if n, _ := strconv.Atoi(string(m[i+1])); n > need {
			break
		} else if n < need {
			return fmt.Errorf("%s is too old: version %s or later is needed", exe, needs)
		}
	}
	return nil
}

// callGIFOptimizer has the program replace the files that get smaller. each is
// told about every file as it is done. The error is the program's exit code
// too, which says no more than that some file failed.
func callGIFOptimizer(ctx context.Context, exe string, lossy bool, paths []string, each func(gifResult)) error {
	if len(paths) == 0 {
		return nil // without files it would do the folder in its own settings
	}
	args := []string{"--replace", "--no-pause", "--json", "--files-from=-"}
	if lossy {
		args = append(args, "--lossy")
	}
	cmd := gifOptimizerProcess(ctx, exe, args...)
	cmd.Stdin = strings.NewReader(strings.Join(paths, "\n") + "\n")
	var messages bytes.Buffer
	cmd.Stderr = &messages
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	lines := bufio.NewReader(out)
	for {
		line, err := lines.ReadBytes('\n')
		var r gifResult
		if json.Unmarshal(line, &r) == nil && r.Type == "file" {
			each(r)
		}
		if err != nil {
			break
		}
	}
	err = cmd.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if reason := reasonIn(messages.String()); err != nil && reason != "" {
		return fmt.Errorf("%w: %s", err, reason)
	}
	return err
}

// reasonIn finds the line that says what went wrong in what the program wrote
// for people: the first that calls itself an error, or the last.
func reasonIn(messages string) string {
	last := ""
	for line := range strings.Lines(messages) {
		if line = strings.TrimSpace(line); strings.HasPrefix(line, "Error") || strings.HasPrefix(line, "Fatal error") {
			return line
		} else if line != "" {
			last = line
		}
	}
	return last
}

// newGIF is a GIF the library doesn't have.
type newGIF struct {
	path string
	f    *seenFile
	was  media.ContentKey
	// same are the others of this run with the same bytes.
	same []*newGIF
}

// addNewGIFs optimizes the new GIFs and gives each to add, as it is on disk
// then. left is how many it did not add, for a run that can optimize them:
// a GIF that is in the library is never optimized.
func (id *identifier) addNewGIFs(ctx context.Context, gifs []scannedFile, lossy bool, add func(scannedFile) error, say func(format string, a ...any)) (left int, err error) {
	asIs := func(path string) error {
		st, err := os.Stat(path)
		if err != nil {
			return nil // gone since the scan
		}
		return add(scannedFile{path: path, size: st.Size(), mtimeMs: st.ModTime().UnixMilli()})
	}

	read := make([]*newGIF, len(gifs))
	if err := inParallel(len(gifs), ctx.Err, func(i int) { read[i] = readNewGIF(ctx, gifs[i].path) }); err != nil {
		return len(gifs), err
	}
	var todo []*newGIF
	byBytes := map[media.ContentKey]*newGIF{}
	var again int
	for i, g := range read {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		if g == nil {
			// Unreadable, or a name of a linked file: only that name would
			// get the new bytes.
			if err := asIs(gifs[i].path); err != nil {
				return 0, err
			}
			continue
		}
		known, err := id.knowsBytes(g.f)
		if err != nil {
			return 0, err
		}
		if !known {
			// The library may have what these bytes were made into.
			if known, err = id.takeOptimized(g); err != nil {
				return 0, err
			} else if known {
				again++
			}
		}
		if known {
			if err := asIs(g.path); err != nil {
				return 0, err
			}
		} else if first := byBytes[g.was]; first != nil {
			first.same = append(first.same, g)
		} else {
			byBytes[g.was] = g
			todo = append(todo, g)
		}
	}
	if again > 0 {
		say("%d new GIF(s) are ones the library has optimized already, and were replaced by those", again)
	}
	if len(todo) == 0 {
		return 0, nil
	}
	waiting := func(from int) (n int) {
		for _, g := range todo[from:] {
			n += 1 + len(g.same)
		}
		return n
	}

	exe, err := findGIFOptimizer(ctx)
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}
	if err != nil {
		say("New GIFs can't be optimized: %v", err)
		return waiting(0), nil
	}
	var smaller, failed, done int
	var saved int64
	// finish adds a GIF the program is done with, and those like it.
	finish := func(g *newGIF) error {
		// Its bytes are replaced already, cancelled or not.
		ctx := context.WithoutCancel(ctx)
		if now := readNewGIF(ctx, g.path); now != nil && now.was != g.was {
			if err := retryLocked(ctx, func() error { return media.RememberOriginal(id.db, g.was, now.was) }); err != nil {
				return err
			}
			smaller++
			saved += g.was.Size - now.was.Size
			for _, same := range g.same {
				if copyOver(now.f, same.f) == nil {
					saved += g.was.Size - now.was.Size
				}
			}
		}
		for _, one := range append([]*newGIF{g}, g.same...) {
			if err := asIs(one.path); err != nil {
				return err
			}
		}
		done++
		return nil
	}
	next := time.Now().Add(scanHeartbeatInterval)
	for from := 0; from < len(todo); from += gifsAtOnce {
		some := todo[from:min(from+gifsAtOnce, len(todo))]
		paths := make([]string, len(some))
		waits := make(map[string]*newGIF, len(some))
		for i, g := range some {
			paths[i] = g.path
			waits[g.path] = g
		}
		// Each as it is done, so that a cancel leaves none that was optimized
		// and not recorded.
		var addErr error
		run, stop := context.WithCancel(ctx)
		runErr := runGIFOptimizer(run, exe, lossy, paths, func(r gifResult) {
			g := waits[r.Path]
			if g == nil || addErr != nil {
				return
			}
			delete(waits, r.Path)
			if r.Outcome == "failed" {
				if failed++; failed <= maxWalkWarnings {
					say("Warning: %s was not optimized: %s", r.Path, r.Error)
				}
			}
			if addErr = finish(g); addErr != nil {
				stop() // or it would go on replacing files nobody records
			}
			if time.Now().After(next) {
				next = time.Now().Add(scanHeartbeatInterval)
				say("Optimizing new GIFs: %d of %d", done, len(todo))
			}
		})
		stop()
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		if addErr != nil {
			return 0, addErr
		}
		if runErr != nil && len(waits) == len(some) {
			say("No more new GIFs can be optimized (%d of %d were done): %v", done, len(todo), runErr)
			return waiting(from), nil
		}
		if len(waits) > 0 {
			failed += len(waits)
			say("Warning: gif_optimizer said nothing about %d GIF(s) (%v)", len(waits), runErr)
			for _, g := range some {
				if waits[g.path] != nil {
					if err := finish(g); err != nil {
						return 0, err
					}
				}
			}
		}
	}
	say("Optimized %d new GIF(s), saving %s", smaller, media.FormatBytes(saved))
	if failed > 0 {
		say("%d could not be optimized and were added as they are", failed)
	}
	return 0, nil
}

// readNewGIF reads a GIF through. It gives nil for one that can't be read, and
// for one with more than one name or a name that can't be put in a list.
func readNewGIF(ctx context.Context, path string) *newGIF {
	f, err := seeFile(path)
	if err != nil {
		return nil
	}
	if info, err := fileid.Of(path); err != nil || info.Links > 1 {
		return nil
	}
	// The program gets a list of lines of UTF-8, and refuses all of a list
	// that isn't. Windows allows names that are not text.
	if strings.ContainsAny(path, "\r\n") || !utf8.ValidString(path) {
		return nil
	}
	if f.head, err = readHead(path); err != nil {
		return nil
	}
	if f.size > media.ContentHeadBytes {
		if f.whole, err = readWhole(ctx, path); err != nil {
			return nil
		}
	}
	return &newGIF{path: path, f: f, was: f.key()}
}

// knowsBytes tells whether the library has a file with the bytes of f. One it
// has no whole-file hash of counts: identifying f finds that out.
func (id *identifier) knowsBytes(f *seenFile) (bool, error) {
	contents, err := id.contents(f.size, f.head)
	if err != nil {
		return false, err
	}
	for _, c := range contents {
		if f.size <= media.ContentHeadBytes || c.whole == "" || c.whole == f.whole {
			return true, nil
		}
	}
	paths, err := id.unnumbered(f)
	return len(paths) > 0, err
}

// takeOptimized gives a GIF the bytes the library has in place of its own, if
// it has: it becomes a copy of that file.
func (id *identifier) takeOptimized(g *newGIF) (bool, error) {
	content, now, found, err := media.OptimizedContent(id.db, g.was)
	if err != nil || !found {
		return false, err
	}
	rows, err := id.db.Query(`SELECT path FROM media WHERE content_id = ? AND content_id IS NOT NULL ORDER BY path`, content)
	if err != nil {
		return false, err
	}
	var paths []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			rows.Close()
			return false, err
		}
		paths = append(paths, p)
	}
	if err := rows.Close(); err != nil {
		return false, err
	}
	for _, p := range paths {
		f, err := seeFile(p)
		if err != nil || f.size != now.Size {
			continue
		}
		if f.head, err = readHead(p); err != nil {
			continue
		}
		if f.size > media.ContentHeadBytes {
			if f.whole, err = readWhole(context.Background(), p); err != nil {
				continue
			}
		}
		// Only what it holds now says that it is still that content.
		if f.key() == now && copyOver(f, g.f) == nil {
			return true, nil
		}
	}
	return false, nil
}

const gifCopySuffix = ".loki-gif"

// copyOver puts the bytes of one file in place of another's, which keeps its
// date. Both must still be as they were seen.
func copyOver(from, to *seenFile) error {
	for _, f := range []*seenFile{from, to} {
		if now, err := seeFile(f.path); err != nil || now.size != f.size || now.mtimeMs != f.mtimeMs || now.fileID != f.fileID {
			return fmt.Errorf("%s has changed", f.path)
		}
	}
	in, err := os.Open(from.path)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := to.path + gifCopySuffix
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	n, err := io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && n != from.size {
		err = fmt.Errorf("%s has changed", from.path)
	}
	if err == nil {
		err = os.Chtimes(tmp, time.Time{}, time.UnixMilli(to.mtimeMs))
	}
	if err == nil {
		// Refused for a moment while a virus scanner looks at it, as in linkOver.
		for range 4 {
			if err = os.Rename(tmp, to.path); err == nil {
				return nil
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	os.Remove(tmp)
	return err
}
