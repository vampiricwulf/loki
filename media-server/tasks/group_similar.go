package tasks

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"math/rand"
	"runtime"
	"runtime/debug"
	"slices"
	"sort"
	"sync"
	"sync/atomic"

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
// over: that takes about a minute for several hundred thousand images, and
// it is what lets a new image join an old one that had no match before.

const (
	groupSimilarDefault = 98.0
	// groupSimilarLowest is the viewer's lowest setting too. Far below it,
	// pictures that merely share a style would hide each other.
	groupSimilarLowest = 80.0
	groupSimilarRecall = 0.999
	// Two look-alikes that never share a bucket are never compared, unless
	// other files link them. Enough tables to make that rare: more of them
	// cost less time than larger buckets do.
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
	// similarBucketsAtOnce is how many buckets a goroutine takes at a time.
	similarBucketsAtOnce = 64
	// similarScanAlone is the number of files up to which one goroutine
	// compares them with a group's best file faster than several would.
	similarScanAlone = 4096
)

// similarChainMost is the longest chain of look-alikes in which every pair is
// compared: the work grows with the square of the length. A variable for the
// tests.
var similarChainMost = 16384

// similarNearMost is how many pairs of look-alikes in different groups a run
// records. A library holds them and a viewer loads them all, and there is no
// telling how many a low percentage gives. A variable for the tests.
var similarNearMost = 4_000_000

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
	// rank is the file's place among all files in the order that picks the
	// one a set is listed as (media.SimilarRanks): the lower, the better.
	rank int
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
	// Which file of a group the library will list, before there are groups.
	ranks, err := media.SimilarRanks(ctx, q.Db)
	if err != nil {
		return err
	}
	for i := range items {
		items[i].rank = ranks[items[i].path]
	}
	ranks = nil
	// The vectors run to gigabytes on a large library.
	defer debug.FreeOSMemory()
	total := len(items)
	items, run.Blanks = dropBlanks(items)
	if n := total - len(items); n > 0 {
		say("Left out %d image(s) the visual scan saw nothing in, such as transparent ones", n)
	}
	found, err := clusterSimilar(ctx, items, duplicateThresholdScore(pct), func(done, of int) {
		_ = q.SetJobProgress(j.ID, done, of)
	})
	if err != nil {
		return err
	}
	run.Sets, run.Near = found.sets, found.near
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
	say("%d pair(s) of images look alike across groups: recorded, so that a search lists one of the two", len(run.Near))
	if found.left > 0 {
		say("Such pairs are not recorded for %d image(s), whose chains of look-alikes are too long or have too many pairs: a search can list two of them that look alike. A higher percentage makes the chains shorter", found.left)
	}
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

// clusterSimilar groups items around the file each group will be listed as.
// Going from the best file down, a file that is in no group yet takes every
// other such file that is at least minScore similar to it. So a group's files
// all look like the one that stands for it, a group can't creep along a chain
// of look-alikes, and no listed file looks like another listed file: the side
// bar would show it there, and the list once more.
//
// Hashing only decides what gets compared. similarChains links the files that
// are similar and share a bucket, and the taking happens within each chain of
// links. In a chain of up to similarChainMost files every pair is compared;
// the files of longer ones go through the buckets again (groupLongChains).
func clusterSimilar(ctx context.Context, items []similarItem, minScore float32, progress func(done, of int)) (similarFound, error) {
	var found similarFound
	if len(items) < 2 {
		return found, ctx.Err()
	}
	hashing := newSimilarHashing(items, minScore)
	chains, err := hashing.chains(ctx, items, minScore, progress)
	if err != nil {
		return found, err
	}
	best := func(chain []int32) {
		sort.Slice(chain, func(a, b int) bool {
			x, y := chain[a], chain[b]
			return items[x].rank < items[y].rank || (items[x].rank == items[y].rank && x < y)
		})
	}
	var sets [][]string
	var long []int32
	var like []bool
	var apart [][]int32                 // the chains that aren't one group, best file first
	around := make([]int32, len(items)) // the file each one's group formed around
	for _, chain := range chains {
		if len(chain) > similarChainMost {
			long = append(long, chain...)
			continue
		}
		best(chain)
		whole, groups := append([]int32(nil), chain...), 0
		for len(chain) > 1 {
			if err := ctx.Err(); err != nil {
				return found, err
			}
			first, rest := items[chain[0]], chain[1:]
			like = append(like[:0], make([]bool, len(rest))...)
			scan := func(lo, hi int) {
				for k := lo; k < hi; k++ {
					// Not "less than": a broken vector's NaN matches nothing.
					like[k] = dotf(first.vec, items[rest[k]].vec) >= minScore
				}
			}
			if len(rest) < similarScanAlone {
				scan(0, len(rest))
			} else {
				parallelRange(len(rest), scan)
			}
			set := []string{first.path}
			around[chain[0]] = chain[0]
			groups++
			left := rest[:0]
			for k, u := range rest {
				if like[k] {
					set = append(set, items[u].path)
					around[u] = chain[0]
				} else {
					left = append(left, u)
				}
			}
			if len(set) > 1 {
				sets = append(sets, set)
			}
			chain = left
		}
		if len(chain) == 1 {
			around[chain[0]] = chain[0]
			groups++
		}
		if groups > 1 {
			apart = append(apart, whole)
		}
	}
	if len(long) > 0 {
		best(long)
		more, err := hashing.groupLongChains(ctx, items, long, minScore, progress)
		if err != nil {
			return found, err
		}
		sets = append(sets, more...)
	}
	found.sets, found.left = sets, len(long)
	near, left, err := similarNear(ctx, items, apart, around, minScore)
	if err != nil {
		return found, err
	}
	found.left += left
	for _, pair := range near {
		found.near = append(found.near, [2]string{items[pair[0]].path, items[pair[1]].path})
	}
	return found, nil
}

// similarFound is what clusterSimilar makes of the items.
type similarFound struct {
	sets [][]string
	// near has the pairs of files that look alike and are in different groups,
	// or one of them in none: the lower-ranked file first. The whole library
	// never lists both, as one of them is behind its group's best file or the
	// other one is. A search can find both and not that best file; the list
	// goes by these pairs then.
	near [][2]string
	// left is how many files are in chains of look-alikes whose pairs are not
	// in near, too long or with too many pairs.
	left int
}

// similarNear finds the pairs for similarFound.near in chains, each of them
// best file first, as indexes into items, and how many files the chains it
// records none for have. around is the file each item's group formed around,
// itself for a file in no group.
//
// A chain's pairs are all recorded or none of them: a list that knows some of
// a file's look-alikes hides some of what it should and looks finished. The
// shortest chains go first, while similarNearMost isn't passed.
func similarNear(ctx context.Context, items []similarItem, chains [][]int32, around []int32, minScore float32) (near [][2]int32, left int, err error) {
	type row struct{ chain, at int32 }
	var rows []row
	for c, files := range chains {
		for at := 1; at < len(files); at++ {
			rows = append(rows, row{int32(c), int32(at)})
		}
	}
	pairs := make([]atomic.Int64, len(chains))
	// each calls fn with every pair of look-alikes in different groups of the
	// chains it is to look at: the lower-ranked file, then the other.
	each := func(look func(chain int32) bool, fn func(worker int, chain int32, lower, better int32)) {
		var next atomic.Int64
		var wg sync.WaitGroup
		for w := 0; w < runtime.NumCPU(); w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for ctx.Err() == nil {
					lo := int(next.Add(similarBucketsAtOnce)) - similarBucketsAtOnce
					if lo >= len(rows) {
						return
					}
					for _, r := range rows[lo:min(lo+similarBucketsAtOnce, len(rows))] {
						if !look(r.chain) {
							continue
						}
						files := chains[r.chain]
						x := files[r.at]
						for _, y := range files[:r.at] {
							// Not "less than": a broken vector's NaN matches nothing.
							if around[x] != around[y] && dotf(items[x].vec, items[y].vec) >= minScore {
								fn(w, r.chain, x, y)
							}
						}
					}
				}
			}()
		}
		wg.Wait()
	}
	// Count first. A chain with more pairs than a run records needs no end.
	each(func(c int32) bool { return pairs[c].Load() <= int64(similarNearMost) },
		func(_ int, c int32, _, _ int32) { pairs[c].Add(1) })
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	order := make([]int, len(chains))
	for c := range order {
		order[c] = c
	}
	sort.SliceStable(order, func(a, b int) bool { return len(chains[order[a]]) < len(chains[order[b]]) })
	record := make([]bool, len(chains))
	room := int64(similarNearMost)
	for _, c := range order {
		if n := pairs[c].Load(); n <= room {
			record[c] = true
			room -= n
		} else {
			left += len(chains[c])
		}
	}
	found := make([][][2]int32, runtime.NumCPU())
	each(func(c int32) bool { return record[c] },
		func(w int, _ int32, lower, better int32) { found[w] = append(found[w], [2]int32{lower, better}) })
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	for _, of := range found {
		near = append(near, of...)
	}
	// In the items' order, whichever goroutine found a pair.
	sort.Slice(near, func(a, b int) bool {
		return near[a][0] < near[b][0] || (near[a][0] == near[b][0] && near[a][1] < near[b][1])
	})
	return near, left, nil
}

// similarHashing is the tables one run hashes its items into. Every walk
// through them makes the same tables.
type similarHashing struct {
	bits, tables int
	mean         []float32
}

func newSimilarHashing(items []similarItem, minScore float32) similarHashing {
	n := len(items)
	mean := make([]float32, len(items[0].vec))
	for _, it := range items {
		for d, x := range it.vec {
			mean[d] += x / float32(n)
		}
	}
	bits, tables := similarPlan(n, minScore, dotf(mean, mean))
	return similarHashing{bits: bits, tables: tables, mean: mean}
}

// each calls fn with every table in turn, and stops when ctx is done.
func (h similarHashing) each(ctx context.Context, progress func(done, of int), fn func(t int, family lshTable)) error {
	rng := rand.New(rand.NewSource(groupSimilarSeed))
	for t := 0; t < h.tables; t++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		progress(t, h.tables)
		fn(t, newLSHTable(rng, h.bits, len(h.mean), h.mean))
	}
	progress(h.tables, h.tables)
	return ctx.Err()
}

// chains links the items that share a bucket and are at least minScore
// similar. It returns the chains of links with two files or more, each in the
// items' order.
func (h similarHashing) chains(ctx context.Context, items []similarItem, minScore float32, progress func(done, of int)) ([][]int32, error) {
	n := len(items)
	// first[i] is the first item of i's chain, kept exact between tables so
	// that the buckets can be read from many goroutines.
	first := make([]int32, n)
	for i := range first {
		first[i] = int32(i)
	}
	find := func(i int32) int32 {
		for first[i] != i {
			i = first[i]
		}
		return i
	}
	keys := make([]uint64, n) // hash, then index: sorted, a bucket is a run
	err := h.each(ctx, progress, func(_ int, family lshTable) {
		parallelRange(n, func(lo, hi int) {
			for i := lo; i < hi; i++ {
				keys[i] = uint64(family.hash(items[i].vec))<<32 | uint64(i)
			}
		})
		slices.Sort(keys)
		for _, l := range similarLinks(ctx, items, keys, first, minScore) {
			a, b := find(l[0]), find(l[1])
			if a != b {
				first[max(a, b)] = min(a, b)
			}
		}
		// A chain's first item is the lowest, so one pass settles the rest.
		for i, f := range first {
			first[i] = first[f]
		}
	})
	if err != nil {
		return nil, err
	}
	at := make([]int32, n) // 1-based place in chains; 0 = none yet
	var chains [][]int32
	for i, f := range first {
		if int(f) == i {
			continue
		}
		if at[f] == 0 {
			chains = append(chains, []int32{f})
			at[f] = int32(len(chains))
		}
		chains[at[f]-1] = append(chains[at[f]-1], int32(i))
	}
	return chains, nil
}

// groupLongChains forms the groups among files, which are the members of the
// chains too long to compare every pair of, best file first. At a low
// percentage most of a library can hang together in one chain.
//
// It keeps every table's buckets of these files, so that a file is compared
// only with the ones it shares a bucket with: eight bytes for each file and
// table, which is half as much again as the files' vectors at most.
func (h similarHashing) groupLongChains(ctx context.Context, items []similarItem, files []int32, minScore float32, progress func(done, of int)) ([][]string, error) {
	n := len(files)
	// A file is known by its place in files from here on, so a lower number
	// is a better file. order[t] is those numbers bucket after bucket, and
	// bucket[t][f] is where f's bucket starts in it.
	order, bucket := make([][]int32, h.tables), make([][]int32, h.tables)
	keys := make([]uint64, n)
	err := h.each(ctx, progress, func(t int, family lshTable) {
		parallelRange(n, func(lo, hi int) {
			for f := lo; f < hi; f++ {
				keys[f] = uint64(family.hash(items[files[f]].vec))<<32 | uint64(f)
			}
		})
		slices.Sort(keys)
		order[t], bucket[t] = make([]int32, n), make([]int32, n)
		start := 0
		for k, key := range keys {
			if key>>32 != keys[start]>>32 {
				start = k
			}
			f := int32(uint32(key))
			order[t][k], bucket[t][f] = f, int32(start)
		}
	})
	if err != nil {
		return nil, err
	}
	var sets [][]string
	taken := make([]bool, n)
	seen := make([]int32, n) // the last file each was compared with, plus one
	for f := range files {
		if taken[f] {
			continue
		}
		if f%1024 == 0 && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		first := items[files[f]]
		set := []string{first.path}
		for t := range order {
			in, start := order[t], bucket[t][f]
			for k := int(start); k < n && bucket[t][in[k]] == start; k++ {
				// A better file that looked like this one has taken it.
				g := in[k]
				if int(g) <= f || taken[g] || seen[g] == int32(f)+1 {
					continue
				}
				seen[g] = int32(f) + 1
				// Not "less than": a broken vector's NaN matches nothing.
				if dotf(first.vec, items[files[g]].vec) >= minScore {
					taken[g] = true
					set = append(set, items[files[g]].path)
				}
			}
		}
		if len(set) > 1 {
			sets = append(sets, set)
		}
	}
	return sets, nil
}

// similarLinks compares the items within each bucket of keys and returns the
// similar pairs that first doesn't have in one chain yet, leaving out pairs
// that the others it returns already tie together.
func similarLinks(ctx context.Context, items []similarItem, keys []uint64, first []int32, minScore float32) [][2]int32 {
	var buckets [][2]int // from, to
	for lo := 0; lo < len(keys); {
		hi := lo + 1
		for hi < len(keys) && keys[hi]>>32 == keys[lo]>>32 {
			hi++
		}
		if hi-lo > 1 {
			buckets = append(buckets, [2]int{lo, hi})
		}
		lo = hi
	}
	workers := max(1, min(runtime.NumCPU(), len(buckets)))
	found := make([][][2]int32, workers)
	var next atomic.Int64
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			var tied []int32 // per bucket: the first member each is tied to
			find := func(i int32) int32 {
				for tied[i] != i {
					tied[i] = tied[tied[i]]
					i = tied[i]
				}
				return i
			}
			for ctx.Err() == nil {
				from := int(next.Add(similarBucketsAtOnce)) - similarBucketsAtOnce
				if from >= len(buckets) {
					return
				}
				for _, b := range buckets[from:min(from+similarBucketsAtOnce, len(buckets))] {
					members := keys[b[0]:b[1]]
					tied = tied[:0]
					for i := range members {
						tied = append(tied, int32(i))
					}
					for i := range members {
						x := int32(uint32(members[i]))
						for k := i + 1; k < len(members); k++ {
							y := int32(uint32(members[k]))
							if first[x] == first[y] {
								continue
							}
							a, c := find(int32(i)), find(int32(k))
							// Not "less than": a broken vector's NaN matches nothing.
							if a == c || !(dotf(items[x].vec, items[y].vec) >= minScore) {
								continue
							}
							tied[max(a, c)] = min(a, c)
							found[w] = append(found[w], [2]int32{x, y})
						}
					}
				}
			}
		}(w)
	}
	wg.Wait()
	var links [][2]int32
	for _, f := range found {
		links = append(links, f...)
	}
	return links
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
