package tasks

import (
	"context"
	"database/sql"
	"math"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/stevecastle/shrike/jobqueue"
	"github.com/stevecastle/shrike/media"
)

// angled is a vector whose cosine to (1,0,0,0) is cos, leaning along axis.
func angled(cos float64, axis int) []float32 {
	v := make([]float32, 4)
	v[0] = float32(cos)
	v[axis] = float32(math.Sqrt(1 - cos*cos))
	return v
}

func claimGroupSimilar(t *testing.T, q *jobqueue.Queue, args ...string) *jobqueue.Job {
	t.Helper()
	if _, err := q.AddJob("", "group-similar", args, "", nil); err != nil {
		t.Fatal(err)
	}
	j, err := q.ClaimJob()
	if err != nil || j == nil {
		t.Fatalf("claim: %v %v", j, err)
	}
	return j
}

func runGroupSimilar(t *testing.T, q *jobqueue.Queue, args ...string) {
	t.Helper()
	j := claimGroupSimilar(t, q, args...)
	if err := GetTasks()["group-similar"].Fn(j, q, &sync.Mutex{}); err != nil {
		t.Fatalf("%v\n%s", err, strings.Join(q.Jobs[j.ID].Stdout, "\n"))
	}
	if got := q.GetJob(j.ID).State; got != jobqueue.StateCompleted {
		t.Fatalf("state = %v\n%s", got, strings.Join(q.Jobs[j.ID].Stdout, "\n"))
	}
}

func similarSets(t *testing.T, db *sql.DB) ([][]string, media.SimilarSetsView) {
	t.Helper()
	view, err := media.SimilarSets(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	var sets [][]string
	for _, s := range view.Sets {
		s = append([]string(nil), s...)
		sort.Strings(s)
		sets = append(sets, s)
	}
	sort.Slice(sets, func(a, b int) bool { return sets[a][0] < sets[b][0] })
	return sets, view
}

func addImage(t *testing.T, db *sql.DB, path string, v []float32) {
	t.Helper()
	if _, err := db.Exec(`INSERT OR IGNORE INTO media (path) VALUES (?)`, path); err != nil {
		t.Fatal(err)
	}
	if err := media.UpsertEmbedding(db, path, ActiveEmbedModel().ID, unit(v), 0); err != nil {
		t.Fatal(err)
	}
}

func TestGroupSimilarGroupsImagesAtTheThreshold(t *testing.T) {
	q := newFindDuplicatesQueue(t, map[string][]float32{
		"a.png":   {1, 0, 0, 0},
		"a2.jpg":  angled(0.99, 1),
		"far.png": angled(0.95, 2),
		"a.mp4":   {1, 0, 0, 0}, // one frame says little about a video
		"b.png":   {0, 0, 0, 1},
	})
	runGroupSimilar(t, q)
	sets, view := similarSets(t, q.Db)
	if want := [][]string{{"a.png", "a2.jpg"}}; !reflect.DeepEqual(sets, want) {
		t.Errorf("sets = %v, want %v", sets, want)
	}
	if view.Threshold != 98 || view.RunAt == 0 {
		t.Errorf("view = %+v, want 98%% and a run time", view)
	}
	var n int
	if err := q.Db.QueryRow(`SELECT COUNT(*) FROM duplicate_member`).Scan(&n); err != nil || n != 0 {
		t.Errorf("wrote %d duplicate rows (%v)", n, err)
	}
}

// Within a set, the job records which files show as 100% alike.
func TestGroupSimilarRecordsWhichFilesLookTheSame(t *testing.T) {
	q := newFindDuplicatesQueue(t, map[string][]float32{
		"a.png":         {1, 0, 0, 0},
		"a-resaved.jpg": angled(0.9999, 1),
		"a-edited.png":  angled(0.99, 2),
	})
	for p, width := range map[string]int{"a.png": 3, "a-resaved.jpg": 2, "a-edited.png": 1} {
		if _, err := q.Db.Exec(`UPDATE media SET width = ?, height = 1 WHERE path = ?`, width, p); err != nil {
			t.Fatal(err)
		}
	}
	runGroupSimilar(t, q)
	view, err := media.SimilarSets(context.Background(), q.Db)
	if err != nil {
		t.Fatal(err)
	}
	if want := [][]string{{"a.png", "a-resaved.jpg", "a-edited.png"}}; !reflect.DeepEqual(view.Sets, want) {
		t.Fatalf("sets = %v, want %v", view.Sets, want)
	}
	if want := [][]int{{0, 0, 2}}; !reflect.DeepEqual(view.Matches, want) {
		t.Errorf("matches = %v, want %v", view.Matches, want)
	}
}

// A new image can match an old one that matched nothing until now, or a file
// already in a set.
func TestGroupSimilarConnectsNewImagesWithOldOnes(t *testing.T) {
	q := newFindDuplicatesQueue(t, map[string][]float32{
		"old-alone.png": {1, 0, 0, 0},
		"set1.png":      {0, 1, 0, 0},
		"set2.png":      {0, 1, 0, 0},
	})
	runGroupSimilar(t, q)
	addImage(t, q.Db, "new1.png", []float32{1, 0, 0, 0})
	addImage(t, q.Db, "new2.png", []float32{0, 1, 0, 0})
	runGroupSimilar(t, q)
	sets, _ := similarSets(t, q.Db)
	if want := [][]string{{"new1.png", "old-alone.png"}, {"new2.png", "set1.png", "set2.png"}}; !reflect.DeepEqual(sets, want) {
		t.Errorf("sets = %v, want %v", sets, want)
	}
}

// Transparent PNGs scan as a plain black square, so different ones get the
// very same vector. Only that, on files of several shapes, marks them.
func TestGroupSimilarLeavesOutFilesTheScanSawNothingIn(t *testing.T) {
	q := newFindDuplicatesQueue(t, map[string][]float32{
		"blank1.png": {1, 0, 0, 0}, "blank2.png": {1, 0, 0, 0}, "blank3.png": {1, 0, 0, 0},
		"nearly.png": angled(0.995, 1),
		"copy1.png":  {0, 0, 0, 1}, "copy2.png": {0, 0, 0, 1}, "copy3.png": {0, 0, 0, 1},
	})
	for p, wh := range map[string][2]int{
		"blank1.png": {512, 128}, "blank2.png": {256, 256}, "blank3.png": {100, 300}, "nearly.png": {64, 64},
		"copy1.png": {1000, 500}, "copy2.png": {500, 250}, "copy3.png": {333, 167},
	} {
		if _, err := q.Db.Exec(`UPDATE media SET width=?, height=? WHERE path=?`, wh[0], wh[1], p); err != nil {
			t.Fatal(err)
		}
	}
	runGroupSimilar(t, q)
	sets, _ := similarSets(t, q.Db)
	if want := [][]string{{"copy1.png", "copy2.png", "copy3.png"}}; !reflect.DeepEqual(sets, want) {
		t.Errorf("sets = %v, want %v", sets, want)
	}
	for _, p := range []string{"blank1.png", "nearly.png"} {
		if near, err := SimilarImagesNear(q.Db, p, 98); err != nil || len(near) != 0 {
			t.Errorf("near %s = %v, %v; want none", p, near, err)
		}
	}
}

// A workflow runs the job without a percentage; it must not undo the user's.
func TestGroupSimilarReusesTheLastThreshold(t *testing.T) {
	q := newFindDuplicatesQueue(t, map[string][]float32{"a.png": {1, 0, 0, 0}, "b.png": angled(0.95, 1)})
	runGroupSimilar(t, q, "--threshold", "94")
	runGroupSimilar(t, q)
	if sets, view := similarSets(t, q.Db); len(sets) != 1 || view.Threshold != 94 {
		t.Errorf("sets = %v at %v%%, want one at 94%%", sets, view.Threshold)
	}
	runGroupSimilar(t, q, "--threshold", "99")
	if sets, _ := similarSets(t, q.Db); len(sets) != 0 {
		t.Errorf("sets = %v at 99%%, want none", sets)
	}
}

func TestGroupSimilarCanceledKeepsTheOldSets(t *testing.T) {
	q := newFindDuplicatesQueue(t, map[string][]float32{"a.png": {1, 0, 0, 0}, "b.png": {1, 0, 0, 0}})
	runGroupSimilar(t, q)
	before, _ := similarSets(t, q.Db)
	addImage(t, q.Db, "c.png", []float32{1, 0, 0, 0})
	j := claimGroupSimilar(t, q)
	if err := q.CancelJob(j.ID); err != nil {
		t.Fatal(err)
	}
	if err := GetTasks()["group-similar"].Fn(j, q, &sync.Mutex{}); err == nil {
		t.Error("a canceled run reported success")
	}
	if after, _ := similarSets(t, q.Db); !reflect.DeepEqual(after, before) {
		t.Errorf("sets = %v, want the old %v", after, before)
	}
}

func TestGroupSimilarSharesTheEmbedBucket(t *testing.T) {
	if got := ResolveHost("group-similar", ""); got != HostBucketEmbed {
		t.Errorf("host = %q, want %q", got, HostBucketEmbed)
	}
}

func TestSimilarImagesNear(t *testing.T) {
	q := newFindDuplicatesQueue(t, map[string][]float32{
		"a.png": {1, 0, 0, 0}, "close.png": angled(0.99, 1), "closer.png": angled(0.999, 1),
		"looser.png": angled(0.9, 2), "clip.mp4": {1, 0, 0, 0},
	})
	if _, err := q.Db.Exec(`INSERT INTO media (path) VALUES ('unscanned.png')`); err != nil {
		t.Fatal(err)
	}
	paths := func(p string, pct float64) []string {
		hits, err := SimilarImagesNear(q.Db, p, pct)
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, h := range hits {
			out = append(out, h.Path)
		}
		return out
	}
	if got, want := paths("a.png", 98), []string{"closer.png", "close.png"}; !reflect.DeepEqual(got, want) {
		t.Errorf("98%%: %v, want %v", got, want)
	}
	if got, want := paths("a.png", 89), []string{"closer.png", "close.png", "looser.png"}; !reflect.DeepEqual(got, want) {
		t.Errorf("89%%: %v, want %v", got, want)
	}
	for _, p := range []string{"unscanned.png", "clip.mp4", "nowhere.png"} {
		if got := paths(p, 98); len(got) != 0 {
			t.Errorf("%s: %v, want none", p, got)
		}
	}
}

// A broken scan compares as "not less than" anything; it must match nothing.
func TestGroupSimilarIgnoresBrokenVectors(t *testing.T) {
	nan := float32(math.NaN())
	items := []similarItem{
		{path: "a.png", vec: []float32{1, 0}}, {path: "b.png", vec: []float32{nan, nan}}, {path: "c.png", vec: []float32{0, 1}},
	}
	sets, err := clusterSimilar(context.Background(), items, 0.98, func(int, int) {})
	if err != nil || len(sets) != 0 {
		t.Errorf("sets = %v, %v; want none", sets, err)
	}
}

// The viewer offers 80 to 100. Far below that everything is one group.
func TestGroupSimilarKeepsThePercentageInRange(t *testing.T) {
	q := newFindDuplicatesQueue(t, map[string][]float32{"a.png": {1, 0, 0, 0}, "b.png": angled(0.5, 1)})
	runGroupSimilar(t, q, "--threshold", "5")
	if sets, view := similarSets(t, q.Db); len(sets) != 0 || view.Threshold != 80 {
		t.Errorf("sets = %v at %v%%, want none at 80%%", sets, view.Threshold)
	}
}

// Finding the blank scans must not need room for a second copy of them all.
func TestDropBlanksMemory(t *testing.T) {
	const n, dim = 2000, 1152
	items := make([]similarItem, n)
	for i := range items {
		items[i] = similarItem{vec: make([]float32, dim), shape: i % 7, hasShape: true}
		items[i].vec[i%dim] = float32(i + 1)
	}
	perFile := testing.Benchmark(func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if kept, _ := dropBlanks(items); len(kept) != n {
				b.Fatalf("kept %d of %d", len(kept), n)
			}
		}
	}).AllocedBytesPerOp() / n
	if perFile > dim*4/8 {
		t.Errorf("%d bytes per file; the vector itself has %d", perFile, dim*4)
	}
}
