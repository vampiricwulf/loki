package tasks

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"math/rand"
	"runtime/debug"
	"slices"
	"sort"
	"sync"

	"github.com/stevecastle/shrike/embedindex"
	"github.com/stevecastle/shrike/embedvec"
	"github.com/stevecastle/shrike/jobqueue"
	"github.com/stevecastle/shrike/media"
	"github.com/stevecastle/shrike/mediaext"
	"github.com/stevecastle/shrike/stream"
)

// Grouping near-identical images, so that the viewer can show one library
// item per picture. Unlike find-duplicates nothing here is up for review or
// merging, and unlike it every run compares the whole library and starts
// over: that takes a minute or two for several hundred thousand images, and
// it is what lets a new image join an old one that had no match before.

const (
	groupSimilarDefault = 98.0
	// groupSimilarLowest is the viewer's lowest setting too. Far below it,
	// pictures that merely share a style would hide each other.
	groupSimilarLowest = 80.0
	groupSimilarRecall = 0.999
	// A group's members only have to resemble its first file, so a pair that
	// hashing misses splits a group. Enough tables to make that rare: more
	// of them cost less time than larger buckets do.
	groupSimilarMaxTables = 192
	// groupSimilarFewerBits is how far the buckets may grow, each bit less
	// doubling them, to keep within that many tables.
	groupSimilarFewerBits = 4
	// Up to this many images every pair is compared. Hashing cuts up the
	// space around the mean, and a few images give it too little to go by:
	// two of them always land on opposite sides.
	groupSimilarAllPairs = 2000
	// groupSimilarSeed is fixed: the same library gives the same sets.
	groupSimilarSeed = 1
	// blankShapes is how many different shapes must share one vector, bit for
	// bit, before it counts as "the scan saw nothing" (transparent PNGs scan
	// as a black square). Copies and resizes of a picture keep its shape.
	blankShapes = 3
	// blankScore is how close to such a vector still counts as blank.
	blankScore = 0.98
	// similarNearLimit caps one image's look-alikes.
	similarNearLimit = 100
)

var groupSimilarOptions = []TaskOption{
	{Name: "threshold", Label: "Similarity (%)", Type: "number",
		Description: "Images at least this similar become one library item in the viewer, from 80 to 100. Empty: the percentage of the last run, or 98 the first time"},
}

type similarItem struct {
	path string
	vec  []float32
	// shape is the rounded log of width over height; hasShape is false
	// without recorded dimensions.
	shape    int
	hasShape bool
}

func groupSimilarTask(j *jobqueue.Job, q *jobqueue.Queue, mu *sync.Mutex) error {
	say := func(format string, args ...any) { q.PushJobStdout(j.ID, fmt.Sprintf(format, args...)) }
	err := groupSimilar(j.Ctx, j, q, say)
	if err == nil {
		q.CompleteJob(j.ID)
		return nil
	}
	if j.Ctx.Err() != nil {
		say("Task was canceled; the groups of the last run stay")
		_ = q.CancelJob(j.ID)
		return j.Ctx.Err()
	}
	say("Error: %v", err)
	_ = q.ErrorJob(j.ID)
	return err
}

func groupSimilar(ctx context.Context, j *jobqueue.Job, q *jobqueue.Queue, say func(string, ...any)) error {
	if q.Db == nil {
		return fmt.Errorf("database connection not available")
	}
	opts := ParseOptions(&jobqueue.Job{Arguments: dirTaskTokens(j)}, groupSimilarOptions)
	pct, _ := opts["threshold"].(float64)
	if pct <= 0 {
		last, err := media.SimilarThreshold(ctx, q.Db)
		if err != nil {
			return err
		}
		pct = last
	}
	if pct <= 0 {
		pct = groupSimilarDefault
	}
	pct = max(groupSimilarLowest, min(pct, 100))

	run := media.SimilarRun{Model: ActiveEmbedModel().ID, Threshold: pct}
	say("Grouping images that are at least %g%% similar (model %s). Nothing is merged or deleted", pct, run.Model)
	items, err := loadSimilarItems(ctx, q.Db, run.Model)
	if err != nil {
		return err
	}
	// The vectors run to gigabytes on a large library.
	defer debug.FreeOSMemory()
	total := len(items)
	items, run.Blanks = dropBlanks(items)
	if n := total - len(items); n > 0 {
		say("Left out %d image(s) the visual scan saw nothing in, such as transparent ones", n)
	}
	run.Sets, err = clusterSimilar(ctx, items, duplicateThresholdScore(pct), func(done, of int) {
		_ = q.SetJobProgress(j.ID, done, of)
	})
	if err != nil {
		return err
	}
	run.Looks = looksInSets(run.Sets, items)
	if err := media.ReplaceSimilarSets(ctx, q.Db, run); err != nil {
		return err
	}
	files, same := 0, 0
	for i, s := range run.Sets {
		files += len(s)
		for at, look := range run.Looks[i] {
			if look != at+1 {
				same++
			}
		}
	}
	say("Done: %d image(s) compared, %d of them in %d group(s); %d look the same as another in their group", len(items), files, len(run.Sets), same)
	stream.Broadcast(stream.Message{Type: "similar-sets-updated", Msg: "{}"})
	return nil
}

// similarSameScore is the score from which two files show as 100% similar.
func similarSameScore() float32 { return duplicateThresholdScore(100) }

// looksInSets is media.SameLooks for each set.
func looksInSets(sets [][]string, items []similarItem) [][]int {
	vec := make(map[string][]float32, len(items))
	for _, it := range items {
		vec[it.path] = it.vec
	}
	looks := make([][]int, len(sets))
	for i, set := range sets {
		vecs := make([][]float32, len(set))
		for at, p := range set {
			vecs[at] = vec[p]
		}
		looks[i] = media.SameLooks(set, vecs, similarSameScore())
	}
	return looks
}

// SimilarMatchOf is media.MatchOf with the model and the score the job uses.
func SimilarMatchOf(ctx context.Context, db *sql.DB, paths []string) (map[string]string, error) {
	return media.MatchOf(ctx, db, ActiveEmbedModel().ID, paths, similarSameScore())
}

// loadSimilarItems reads the model's vectors of every image in the library,
// sorted by path so that a run is repeatable.
func loadSimilarItems(ctx context.Context, db *sql.DB, model string) ([]similarItem, error) {
	rows, err := db.QueryContext(ctx, `SELECT e.media_path, e.dim, e.vector, COALESCE(m.width, 0), COALESCE(m.height, 0)
		FROM media_embedding e JOIN media m ON m.path = e.media_path WHERE e.model = ?`, model)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []similarItem
	var blob sql.RawBytes
	for rows.Next() {
		var it similarItem
		var dim int
		var w, h float64
		if err := rows.Scan(&it.path, &dim, &blob, &w, &h); err != nil {
			return nil, err
		}
		if !mediaext.IsImage(it.path) {
			continue
		}
		v, err := embedvec.DecodeDim(blob, dim)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", it.path, err)
		}
		if len(v) == 0 || (len(items) > 0 && len(v) != len(items[0].vec)) {
			continue
		}
		it.vec = embedvec.Normalize(v)
		if w > 0 && h > 0 {
			it.shape, it.hasShape = int(math.Round(math.Log2(w/h)*10)), true
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.Slice(items, func(a, b int) bool { return items[a].path < items[b].path })
	return items, nil
}

// dropBlanks takes out the images the scan saw nothing in, and returns the
// vectors that gave them away.
func dropBlanks(items []similarItem) ([]similarItem, [][]float32) {
	// The files with the same vector, one for each shape. Keyed by a hash:
	// a library's vectors run to gigabytes, so they are not copied.
	type twins struct {
		items [blankShapes]int32
		n     int
	}
	byHash := make(map[uint64][]twins)
	var blanks [][]float32
	for i, it := range items {
		if !it.hasShape {
			continue
		}
		key := hashVector(it.vec)
		same := byHash[key]
		at := slices.IndexFunc(same, func(t twins) bool { return slices.Equal(items[t.items[0]].vec, it.vec) })
		if at < 0 {
			byHash[key] = append(same, twins{items: [blankShapes]int32{int32(i)}, n: 1})
			continue
		}
		t := &same[at]
		known := slices.ContainsFunc(t.items[:t.n], func(k int32) bool { return items[k].shape == it.shape })
		if known || t.n == blankShapes {
			continue
		}
		t.items[t.n] = int32(i)
		t.n++
		if t.n == blankShapes {
			blanks = append(blanks, it.vec)
		}
	}
	if len(blanks) == 0 {
		return items, nil
	}
	blank := make([]bool, len(items))
	parallelRange(len(items), func(lo, hi int) {
		for i := lo; i < hi; i++ {
			blank[i] = isBlank(items[i].vec, blanks)
		}
	})
	kept := items[:0]
	for i, it := range items {
		if !blank[i] {
			kept = append(kept, it)
		}
	}
	return kept, blanks
}

// hashVector is FNV-1a over the numbers' bits.
func hashVector(v []float32) uint64 {
	h := uint64(14695981039346656037)
	for _, x := range v {
		h = (h ^ uint64(math.Float32bits(x))) * 1099511628211
	}
	return h
}

func isBlank(vec []float32, blanks [][]float32) bool {
	for _, b := range blanks {
		if dotf(vec, b) >= blankScore {
			return true
		}
	}
	return false
}

// clusterSimilar groups items around centres: a file joins the first centre
// it is at least minScore similar to, and never through another member, so a
// group can't creep along a chain of look-alikes. Candidates come from the
// same hashing as find-duplicates; every one is checked exactly.
func clusterSimilar(ctx context.Context, items []similarItem, minScore float32, progress func(done, of int)) ([][]string, error) {
	n := len(items)
	if n < 2 {
		return nil, ctx.Err()
	}
	dim := len(items[0].vec)
	mean := make([]float32, dim)
	for _, it := range items {
		for d, x := range it.vec {
			mean[d] += x / float32(n)
		}
	}
	bits, tables := similarPlan(n, minScore, dotf(mean, mean))
	rng := rand.New(rand.NewSource(groupSimilarSeed))
	group := make([]int, n) // 1-based; 0 = none
	var centre []int        // centre[g-1] = the item group g formed around
	hashes := make([]uint32, n)
	order := make([]int, n)
	for t := 0; t < tables; t++ {
		progress(t, tables)
		family := newLSHTable(rng, bits, dim, mean)
		parallelRange(n, func(lo, hi int) {
			for i := lo; i < hi; i++ {
				hashes[i] = family.hash(items[i].vec)
			}
		})
		for i := range order {
			order[i] = i
		}
		sort.Slice(order, func(a, b int) bool {
			x, y := order[a], order[b]
			return hashes[x] < hashes[y] || (hashes[x] == hashes[y] && x < y)
		})
		for lo := 0; lo < n; {
			hi := lo + 1
			for hi < n && hashes[order[hi]] == hashes[order[lo]] {
				hi++
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			bucket := order[lo:hi]
			join := func(a int, rest []int) {
				for _, u := range rest {
					// Not "less than": a broken vector's NaN matches nothing.
					if group[u] != 0 || u == a || !(dotf(items[a].vec, items[u].vec) >= minScore) {
						continue
					}
					if group[a] == 0 {
						centre = append(centre, a)
						group[a] = len(centre)
					}
					group[u] = group[a]
				}
			}
			for _, a := range bucket {
				if g := group[a]; g != 0 && centre[g-1] == a {
					join(a, bucket)
				}
			}
			for i, a := range bucket {
				if i%64 == 0 && ctx.Err() != nil {
					return nil, ctx.Err()
				}
				if group[a] == 0 {
					join(a, bucket[i+1:])
				}
			}
			lo = hi
		}
	}
	progress(tables, tables)
	sets := make([][]string, len(centre))
	for i, g := range group {
		if g != 0 {
			sets[g-1] = append(sets[g-1], items[i].path)
		}
	}
	return sets, nil
}

// similarPlan sizes the hashing for n images of which `common` is what they
// share: the squared length of their mean. Up to groupSimilarAllPairs images
// there is one bucket, so every pair is compared.
//
// The hash is taken after the mean is subtracted, and a library's scans are
// mostly mean: two files that score minScore are only about similarRest
// alike in what is left, which is what decides how often they share a
// bucket. That is the typical pair: one whose files lie nearer the mean than
// most has less left, and is found less often than groupSimilarRecall. With
// too many tables to pay for, buckets grow instead, down to
// groupSimilarFewerBits fewer bits; past that no pair right at the
// percentage is found that often.
func similarPlan(n int, minScore, common float32) (bits, tables int) {
	if n <= groupSimilarAllPairs {
		return 0, 1
	}
	bits, _, _ = lshParams(n, minScore)
	rest := similarRest(minScore, common)
	for least := max(1, bits-groupSimilarFewerBits); ; bits-- {
		tables = similarTables(bits, rest)
		if tables <= groupSimilarMaxTables || bits <= least {
			return bits, min(tables, groupSimilarMaxTables)
		}
	}
}

// similarRest is the score of two unit vectors `score` alike once a mean of
// squared length `common` is taken from both, for vectors as near the mean
// as the average one: each keeps 1-common of its length, and their product
// loses common.
func similarRest(score, common float32) float32 {
	if !(common > 0) {
		return score
	}
	if common >= 1 {
		return 0
	}
	return max(0, (score-common)/(1-common))
}

// similarTables is how many hash tables find a pair whose hashed vectors are
// `score` alike with probability groupSimilarRecall.
func similarTables(bits int, score float32) int {
	t := min(float64(score), 0.9999)
	perTable := math.Pow(1-math.Acos(t)/math.Pi, float64(bits))
	if perTable >= 1 {
		return 1
	}
	return int(min(float64(math.MaxInt32), math.Ceil(math.Log(1-groupSimilarRecall)/math.Log(1-perTable))))
}

// SimilarImagesNear lists the images at least pct percent similar to path,
// best first. Nothing for a video, an unscanned file or a blank one.
func SimilarImagesNear(db *sql.DB, path string, pct float64) ([]SimilarHit, error) {
	if !mediaext.IsImage(path) {
		return nil, nil
	}
	model := ActiveEmbedModel().ID
	vec, ok, err := media.GetEmbedding(db, path, model)
	if err != nil || !ok || len(vec) == 0 {
		return nil, err
	}
	blanks, err := media.SimilarBlanks(db, model)
	if err != nil || isBlank(embedvec.Normalize(append([]float32(nil), vec...)), blanks) {
		return nil, err
	}
	hits, err := searchByVectorScored(db, model, vec, similarNearLimit+1, nil, embedindex.ScorePlain)
	if err != nil {
		return nil, err
	}
	minScore := duplicateThresholdScore(pct)
	var near []SimilarHit
	for _, h := range hits {
		if h.Score >= minScore && h.Path != path && mediaext.IsImage(h.Path) && len(near) < similarNearLimit {
			near = append(near, h)
		}
	}
	return near, nil
}
