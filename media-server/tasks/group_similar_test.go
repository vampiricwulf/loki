package tasks

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"math/rand"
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
	found, err := clusterSimilar(context.Background(), items, 0.98, func(int, int) {})
	if err != nil || len(found.sets) != 0 || len(found.near) != 0 {
		t.Errorf("found %v, %v; want nothing", found, err)
	}
}

// The library lists a group as its best file, and the side bar shows what
// looks like the file on screen. A group therefore forms around its best
// file: b is like both others, which are not like each other, and whichever
// reason makes b the best, all three are one item.
func TestGroupSimilarFormsAGroupAroundItsBestFile(t *testing.T) {
	for name, setup := range map[string][]string{
		"least censored": {
			`UPDATE media SET width = 10, height = 10, size = 5`,
			`UPDATE media SET width = 5 WHERE path = 'b.png'`,
			`INSERT INTO media_tag_by_category (media_path, tag_label, category_label) VALUES ('a.png', 'mosaic censoring', 'Suggested'), ('c.png', 'bar censor', 'Suggested')`,
		},
		"most pixels": {`UPDATE media SET width = 10, height = 10, size = 5`, `UPDATE media SET width = 11 WHERE path = 'b.png'`},
		"largest":     {`UPDATE media SET width = 10, height = 10, size = 5`, `UPDATE media SET size = 6 WHERE path = 'b.png'`},
	} {
		t.Run(name, func(t *testing.T) {
			q := newFindDuplicatesQueue(t, map[string][]float32{
				"a.png": angled(0.985, 1), "b.png": {1, 0, 0, 0}, "c.png": angled(0.985, 2),
				"other.png": {0, 0, 0, 1},
			})
			for _, stmt := range setup {
				if _, err := q.Db.Exec(stmt); err != nil {
					t.Fatal(err)
				}
			}
			runGroupSimilar(t, q)
			sets, view := similarSets(t, q.Db)
			if want := [][]string{{"a.png", "b.png", "c.png"}}; !reflect.DeepEqual(sets, want) || view.Sets[0][0] != "b.png" {
				t.Errorf("sets = %v, listed as %v; want %v listed as b.png", sets, view.Sets, want)
			}
		})
	}
}

// With nothing else to go by the shorter path stands for a group, then the
// earlier one.
func TestGroupSimilarFormsAGroupAroundTheShorterPath(t *testing.T) {
	// 98.5% like the unit vector along base, leaning along axis: two that
	// lean along different axes are 97% alike, under the default 98%.
	lean := func(base, axis int) []float32 {
		v := make([]float32, 8)
		v[base], v[axis] = 0.985, float32(math.Sqrt(1-0.985*0.985))
		if axis == base {
			v[base] = 1
		}
		return v
	}
	q := newFindDuplicatesQueue(t, map[string][]float32{
		"aa.png": lean(0, 1), "b.png": lean(0, 0), "cc.png": lean(0, 2),
		"p1.png": lean(4, 5), "p0.png": lean(4, 4), "p2.png": lean(4, 6),
	})
	runGroupSimilar(t, q)
	sets, _ := similarSets(t, q.Db)
	if want := [][]string{{"aa.png", "b.png", "cc.png"}, {"p0.png", "p1.png", "p2.png"}}; !reflect.DeepEqual(sets, want) {
		t.Errorf("sets = %v, want %v", sets, want)
	}
}

// longChains makes every chain of look-alikes count as too long to compare
// every pair of, until the test ends.
func longChains(t *testing.T) {
	most := similarChainMost
	similarChainMost = 1
	t.Cleanup(func() { similarChainMost = most })
}

// No file that is listed looks like another that is listed: it would be in
// that one's side bar and in the list as well.
func TestGroupSimilarListsNoLookAlikeOfAListedFile(t *testing.T) {
	t.Run("chains", noLookAlikeIsListed)
	t.Run("long chains", func(t *testing.T) {
		longChains(t)
		noLookAlikeIsListed(t)
	})
}

func noLookAlikeIsListed(t *testing.T) {
	// Families of pictures strung out along a line, so that the ends of one
	// are unlike each other.
	const dim = 16
	rng := rand.New(rand.NewSource(9))
	var items []similarItem
	for family := 0; family < 60; family++ {
		v := make([]float32, dim)
		for d := range v {
			v[d] = float32(rng.NormFloat64())
		}
		v = unit(v)
		for member := 0; member < 12; member++ {
			next := make([]float32, dim)
			for d := range next {
				next[d] = v[d] + 0.06*float32(rng.NormFloat64())
			}
			v = unit(next)
			items = append(items, similarItem{path: fmt.Sprintf("%02d-%02d.png", family, member), vec: v, rank: rng.Intn(1 << 20)})
		}
	}
	const minScore = 0.98
	found, err := clusterSimilar(context.Background(), items, minScore, func(int, int) {})
	if err != nil {
		t.Fatal(err)
	}
	sets := found.sets
	at := map[string]int{}
	for i, it := range items {
		at[it.path] = i
	}
	listed := make([]bool, len(items))
	for i := range listed {
		listed[i] = true
	}
	hidden := 0
	grouped := map[string]bool{}
	for _, set := range sets {
		for _, p := range set {
			if grouped[p] {
				t.Fatalf("%s is in two groups", p)
			}
			grouped[p] = true
		}
		best := at[set[0]]
		for _, p := range set[1:] {
			if items[at[p]].rank < items[best].rank {
				best = at[p]
			}
		}
		for _, p := range set {
			if at[p] != best {
				listed[at[p]] = false
				hidden++
				if dotf(items[at[p]].vec, items[best].vec) < minScore {
					t.Fatalf("%s is in the group of %s and unlike it", p, items[best].path)
				}
			}
		}
	}
	if hidden < 100 {
		t.Fatalf("only %d files are behind another: the families are too loose to say anything", hidden)
	}
	for i := range items {
		for k := i + 1; k < len(items); k++ {
			if listed[i] && listed[k] && dotf(items[i].vec, items[k].vec) >= minScore {
				t.Fatalf("%s and %s are both listed and look alike", items[i].path, items[k].path)
			}
		}
	}
	// What is left to the list: the pairs that look alike across groups. In
	// chains too long to compare every pair of, none are recorded, and the
	// run says for how many files.
	if similarChainMost == 1 {
		chained := 0 // every file that looks like another is in a chain
		for i := range items {
			for k := range items {
				if i != k && dotf(items[i].vec, items[k].vec) >= minScore {
					chained++
					break
				}
			}
		}
		if len(found.near) != 0 || found.left != chained {
			t.Fatalf("%d pairs recorded and %d files left out; want none and the %d in chains", len(found.near), found.left, chained)
		}
		return
	}
	group := map[string]int{}
	for i, set := range sets {
		for _, p := range set {
			group[p] = i + 1
		}
	}
	apart := func(a, b string) bool { return group[a] == 0 || group[a] != group[b] }
	want := map[[2]string]bool{}
	for i := range items {
		for k := range items {
			a, b := items[i], items[k]
			lower := a.rank > b.rank || (a.rank == b.rank && i > k)
			if lower && apart(a.path, b.path) && dotf(a.vec, b.vec) >= minScore {
				want[[2]string{a.path, b.path}] = true
			}
		}
	}
	if len(want) < 20 {
		t.Fatalf("only %d pairs look alike across groups: too few to say anything", len(want))
	}
	if found.left != 0 || len(found.near) != len(want) {
		t.Fatalf("%d pairs recorded, %d files left out; want %d and none", len(found.near), found.left, len(want))
	}
	for _, pair := range found.near {
		if !want[pair] {
			t.Fatalf("recorded %v, which is no pair of look-alikes in different groups with the lower-ranked file first", pair)
		}
		delete(want, pair) // none twice
	}
}

// onCircle is a direction at deg degrees in the plane of the first two axes,
// tilted by tilt degrees towards the third.
func onCircle(deg, tilt float64) []float32 {
	rad := math.Pi / 180
	return []float32{
		float32(math.Cos(deg*rad) * math.Cos(tilt*rad)), float32(math.Sin(deg*rad) * math.Cos(tilt*rad)),
		float32(math.Sin(tilt * rad)), 0,
	}
}

// acrossGroups is two groups, c1 with m1 and c2 with m2, and s0 in none. m1
// looks like m2 and like s0, and nothing else looks alike across them: two
// steps of 10 or 11 degrees are within 98%, three are not.
func acrossGroups() map[string][]float32 {
	return map[string][]float32{
		"c1.png": onCircle(0, 0), "m1.png": onCircle(10, 0), "m2.png": onCircle(21, 0), "c2.png": onCircle(31, 0),
		"s0.png": onCircle(10, 11),
	}
}

// nearPairs is the pairs a view records, each as the file that names the
// other and then that other.
func nearPairs(view media.SimilarSetsView) [][2]string {
	pathOf := map[int]string{}
	for i, id := range view.Near.IDs {
		pathOf[id] = view.Near.Paths[i]
	}
	pairs := [][2]string{}
	for i, list := range view.Near.Lists {
		for _, id := range list {
			pairs = append(pairs, [2]string{view.Near.Paths[i], pathOf[id]})
		}
	}
	sort.Slice(pairs, func(a, b int) bool { return pairs[a][0]+pairs[a][1] < pairs[b][0]+pairs[b][1] })
	return pairs
}

// Two files of different groups can look alike while neither looks like the
// other group's best file. A search that finds both and neither best file
// would list both, each in the other's side bar. The job records such pairs,
// and those with a file that is in no group, for the list to go by.
func TestGroupSimilarRecordsLookAlikesInDifferentGroups(t *testing.T) {
	q := newFindDuplicatesQueue(t, acrossGroups())
	runGroupSimilar(t, q)
	sets, view := similarSets(t, q.Db)
	if want := [][]string{{"c1.png", "m1.png"}, {"c2.png", "m2.png"}}; !reflect.DeepEqual(sets, want) {
		t.Fatalf("sets = %v, want %v", sets, want)
	}
	if got, want := nearPairs(view), [][2]string{{"m2.png", "m1.png"}, {"s0.png", "m1.png"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("look-alikes across groups = %v, want %v", got, want)
	}
	var log string
	for _, j := range q.Jobs {
		log = strings.Join(j.Stdout, "\n")
	}
	if !strings.Contains(log, "2 pair(s)") || strings.Contains(log, "not recorded") {
		t.Errorf("the job says:\n%s\nwant the 2 pairs, and nothing about pairs it left out", log)
	}
}

// The pairs are recorded for a whole chain of look-alikes or not at all, the
// shortest chains first, while a run's pairs stay within what a library can
// hold. The job says how many files it recorded none for.
func TestGroupSimilarRecordsNoMorePairsThanFit(t *testing.T) {
	most := similarNearMost
	similarNearMost = 2
	t.Cleanup(func() { similarNearMost = most })
	vectors := acrossGroups() // a chain of five files with two pairs
	// And a chain of four with one pair, far from the first.
	for name, deg := range map[string]float64{"d1.png": 0, "n1.png": 10, "n2.png": 21, "d2.png": 31} {
		v := onCircle(deg, 0)
		vectors[name] = []float32{0, 0, v[0], v[1]}
	}
	q := newFindDuplicatesQueue(t, vectors)
	runGroupSimilar(t, q)
	_, view := similarSets(t, q.Db)
	if got, want := nearPairs(view), [][2]string{{"n2.png", "n1.png"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("look-alikes across groups = %v, want %v", got, want)
	}
	var log string
	for _, j := range q.Jobs {
		log = strings.Join(j.Stdout, "\n")
	}
	if !strings.Contains(log, "not recorded for 5 image(s)") {
		t.Errorf("the job says:\n%s\nwant it to say that 5 images have no pairs recorded", log)
	}
}

// libraryLike makes n scans that have most of their direction in common, as a
// real library's do, and twins more that are each `score` similar to one of
// the first: a.png's twin is a.twin.png.
func libraryLike(n, twins int, common, score float64) []similarItem {
	const dim = 64
	rng := rand.New(rand.NewSource(5))
	spread := func() []float64 {
		v := make([]float64, dim)
		var sum float64
		for d := 1; d < dim; d++ {
			v[d] = rng.NormFloat64()
			sum += v[d] * v[d]
		}
		for d := range v {
			v[d] /= math.Sqrt(sum)
		}
		return v
	}
	items := make([]similarItem, 0, n+twins)
	for i := 0; i < n; i++ {
		own := spread()
		v := make([]float32, dim)
		v[0] = float32(math.Sqrt(common))
		for d := 1; d < dim; d++ {
			v[d] = float32(math.Sqrt(1-common) * own[d])
		}
		items = append(items, similarItem{path: fmt.Sprintf("%05d.png", i), vec: unit(v)})
	}
	for i := 0; i < twins; i++ {
		// Turned away from its first by acos(score), in a direction of its own.
		first, turn := items[i].vec, spread()
		var along float64
		for d := range turn {
			along += turn[d] * float64(first[d])
		}
		var sum float64
		for d := range turn {
			turn[d] -= along * float64(first[d])
			sum += turn[d] * turn[d]
		}
		v := make([]float32, dim)
		for d := range v {
			v[d] = float32(score*float64(first[d]) + math.Sqrt(1-score*score)*turn[d]/math.Sqrt(sum))
		}
		items = append(items, similarItem{path: fmt.Sprintf("%05d.twin.png", i), vec: unit(v)})
	}
	sort.Slice(items, func(a, b int) bool { return items[a].path < items[b].path })
	return items
}

// A library's scans share most of their direction, and the buckets that pick
// what to compare are made after taking that part out. What is left of two
// look-alikes is much less alike than their score says, so the number of
// rounds has to come from that, or pairs are never compared at all.
func TestGroupSimilarFindsPairsInALibraryWhoseScansAreMuchAlike(t *testing.T) {
	const twins = 500
	// The scans of one model have about this much in common.
	items := libraryLike(6000, twins, 0.67, 0.965)
	found, err := clusterSimilar(context.Background(), items, duplicateThresholdScore(96), func(int, int) {})
	if err != nil {
		t.Fatal(err)
	}
	sets := found.sets
	together := 0
	for _, set := range sets {
		in := map[string]bool{}
		for _, p := range set {
			in[p] = true
		}
		for _, p := range set {
			if in[strings.TrimSuffix(p, ".png")+".twin.png"] {
				together++
			}
		}
	}
	// The job aims at 999 in 1000.
	if together < twins-2 {
		t.Errorf("%d of %d pairs that are 96.5%% alike were grouped", together, twins)
	}
	// Chains too long to compare every pair of give the same groups here: a
	// pair is its whole chain, and it shares the bucket that linked it.
	longChains(t)
	found, err = clusterSimilar(context.Background(), items, duplicateThresholdScore(96), func(int, int) {})
	if err != nil {
		t.Fatal(err)
	}
	long := found.sets
	for _, s := range [][][]string{sets, long} {
		sort.Slice(s, func(a, b int) bool { return s[a][0] < s[b][0] })
	}
	if !reflect.DeepEqual(long, sets) {
		t.Errorf("%d groups by way of the buckets, %d by comparing every pair of a chain", len(long), len(sets))
	}
}

// A large library at 94% needs more tables than the job pays for; larger
// buckets get it there with fewer.
func TestSimilarPlanGrowsBucketsToKeepTheTablesFew(t *testing.T) {
	const n, common = 500000, 0.67
	minScore := duplicateThresholdScore(94)
	most, _, _ := lshParams(n, minScore)
	bits, tables := similarPlan(n, minScore, common)
	perTable := math.Pow(1-math.Acos(float64(similarRest(minScore, common)))/math.Pi, float64(bits))
	found := 1 - math.Pow(1-perTable, float64(tables))
	if bits >= most || tables > groupSimilarMaxTables || found < groupSimilarRecall {
		t.Errorf("%d bits (of %d) and %d tables find %.4f of the pairs at the percentage", bits, most, tables, found)
	}
	// At 80% no number of tables is enough: the buckets stop growing.
	if bits, tables := similarPlan(n, duplicateThresholdScore(80), common); bits != most-groupSimilarFewerBits || tables != groupSimilarMaxTables {
		t.Errorf("at 80%%: %d bits and %d tables, want %d and %d", bits, tables, most-groupSimilarFewerBits, groupSimilarMaxTables)
	}
	// Scans with nothing in common hash as they score.
	if got := similarRest(0.96, 0); got != 0.96 {
		t.Errorf("rest of 0.96 with nothing in common = %v", got)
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
