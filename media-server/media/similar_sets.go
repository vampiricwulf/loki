package media

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/stevecastle/shrike/embedvec"
)

// Sets of near-identical images, rebuilt as a whole by the "group-similar"
// job. The viewer shows one library item per set. They say nothing about
// what should be merged or deleted: that is what the duplicate tables
// (duplicates.go) are for, and neither reads the other.

// SimilarRun is the outcome of one group-similar job.
type SimilarRun struct {
	Model     string
	Threshold float64 // percent
	Sets      [][]string
	// Looks has a number for each path in Sets: files of a set with the same
	// one look the same (SameLooks). Without it none do.
	Looks [][]int
	// Blanks are the vectors of images the scan saw nothing in.
	Blanks [][]float32
	// Near has the pairs of files that look alike without being in one set:
	// the two are in different sets, or one of them is in none.
	Near [][2]string
}

// SimilarSetsView is what the viewer loads.
type SimilarSetsView struct {
	RunAt     int64   `json:"runAt"` // Unix seconds; 0 before the first run
	Threshold float64 `json:"threshold"`
	// Sets lists each set's paths, the one that stands for it first.
	Sets [][]string `json:"sets"`
	// Copies has, for each path in Sets, the place in its set of the first
	// file with the same contents: its own place if there is none before it.
	Copies [][]int `json:"copies"`
	// Matches has, for each path in Sets, the place in its set of the first
	// file that looks the same and is censored as much: its own place if there
	// is none before it. A copy whose scan is out of date isn't one of them, so
	// a reader that hides matches hides the files of Copies too.
	Matches [][]int `json:"matches"`
	// Censored has, for each path in Sets, how much of the picture its tags
	// say is covered (censorLevelSQL): a set is ordered by it first, and a
	// viewer can leave the more censored files out of what it plays.
	Censored [][]int `json:"censored"`
	// Near is for a list that has only some of the library's files.
	Near SimilarNear `json:"near"`
}

// SimilarNear is the files that look like a file outside their set, or like
// one while in no set themselves. A set forms around its best file, so in the
// whole library no two listed files look alike. A search can leave out a
// set's best file, and then files of two sets can both be listed and look
// alike: with this a viewer can list one of the two.
//
// The four lists go together, one entry for each file.
type SimilarNear struct {
	Paths []string `json:"paths"`
	// Ranks orders the files as a set orders its own, a lower number for the
	// better file. Only the order counts, and it is today's, not the run's.
	Ranks []int `json:"ranks"`
	// IDs are the numbers Lists names files by.
	IDs []int `json:"ids"`
	// Lists has the files each one looks like. A pair is in one of its two
	// files' lists. A number that isn't in IDs is of a file that has gone.
	Lists [][]int `json:"lists"`
	// Censored is each file's level, as in SimilarSetsView.
	Censored []int `json:"censored"`
}

func initSimilarSchema(db *sql.DB) error {
	for _, s := range []string{
		`CREATE TABLE IF NOT EXISTS similar_member (
			media_path TEXT PRIMARY KEY,
			set_id     INTEGER NOT NULL,
			look       INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE IF NOT EXISTS similar_state (
			id        INTEGER PRIMARY KEY CHECK (id = 1),
			model     TEXT NOT NULL,
			threshold REAL NOT NULL,
			run_at    INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS similar_blank (
			model  TEXT NOT NULL,
			vector BLOB NOT NULL
		)`,
	} {
		if _, err := db.Exec(s); err != nil {
			return fmt.Errorf("similar sets schema: %w", err)
		}
	}
	// A table from before looks were recorded. 0 is "not known".
	_, _ = db.Exec(`ALTER TABLE similar_member ADD COLUMN look INTEGER NOT NULL DEFAULT 0`)
	// And from before look-alikes in other sets were (SimilarRun.Near). A file
	// that has one gets a number, near_id, and near is the numbers of those it
	// looks like, as JSON: a pair is with one of its two files. Such a file
	// that is in no set has a row with a set_id of its own; a set of one is no
	// set to any reader. Being columns here, they follow a file that moves and
	// go with one that is removed, like its place in a set.
	_, _ = db.Exec(`ALTER TABLE similar_member ADD COLUMN near_id INTEGER NOT NULL DEFAULT 0`)
	_, _ = db.Exec(`ALTER TABLE similar_member ADD COLUMN near TEXT NOT NULL DEFAULT '[]'`)
	return nil
}

// ReplaceSimilarSets swaps every stored set for run's, all or nothing.
func ReplaceSimilarSets(ctx context.Context, db *sql.DB, run SimilarRun) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, table := range []string{"similar_member", "similar_blank", "similar_state"} {
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+table); err != nil {
			return err
		}
	}
	// Each file of a pair gets a number, and the first of the two the list.
	nearID := map[string]int{}
	near := map[string][]string{}
	for _, pair := range run.Near {
		for _, p := range pair {
			if nearID[p] == 0 {
				nearID[p] = len(nearID) + 1
			}
		}
		near[pair[0]] = append(near[pair[0]], strconv.Itoa(nearID[pair[1]]))
	}
	member, err := tx.PrepareContext(ctx, `INSERT INTO similar_member (media_path, set_id, look, near_id, near) VALUES (?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer member.Close()
	add := func(p string, set, look int) error {
		_, err := member.ExecContext(ctx, p, set, look, nearID[p], "["+strings.Join(near[p], ",")+"]")
		delete(nearID, p)
		return err
	}
	for i, set := range run.Sets {
		for at, p := range set {
			look := 0
			if i < len(run.Looks) && at < len(run.Looks[i]) {
				look = run.Looks[i][at]
			}
			if err := add(p, i+1, look); err != nil {
				return err
			}
		}
	}
	// What is left has a look-alike and is in no set.
	alone := make([]string, 0, len(nearID))
	for p := range nearID {
		alone = append(alone, p)
	}
	sort.Strings(alone)
	for i, p := range alone {
		if err := add(p, len(run.Sets)+1+i, 0); err != nil {
			return err
		}
	}
	for _, v := range run.Blanks {
		if _, err := tx.ExecContext(ctx, `INSERT INTO similar_blank (model, vector) VALUES (?, ?)`, run.Model, embedvec.Encode(v)); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO similar_state (id, model, threshold, run_at) VALUES (1, ?, ?, ?)`,
		run.Model, run.Threshold, time.Now().Unix()); err != nil {
		return err
	}
	return tx.Commit()
}

// SimilarThreshold is the percentage of the last run, 0 before the first.
func SimilarThreshold(ctx context.Context, db *sql.DB) (float64, error) {
	var pct float64
	err := db.QueryRowContext(ctx, `SELECT threshold FROM similar_state`).Scan(&pct)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return pct, err
}

// SimilarBlanks lists the model's blank-image vectors (SimilarRun.Blanks).
func SimilarBlanks(db *sql.DB, model string) ([][]float32, error) {
	rows, err := db.Query(`SELECT vector FROM similar_blank WHERE model = ?`, model)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out [][]float32
	for rows.Next() {
		var blob []byte
		if err := rows.Scan(&blob); err != nil {
			return nil, err
		}
		v, err := embedvec.Decode(blob)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// How much of a picture its tags say is covered: 0 for nothing, 1 for parts hidden
// by the scene itself (steam, hair), 2 for parts covered over. The tagger gives
// some files both "censored" and "uncensored"; those count as 1. A file without
// any of these tags counts as 0, so one not tagged yet is ranked by its size.
const censorLevelSQL = `SELECT media_path, CASE
	  WHEN MAX(kind = 'none') THEN MIN(MAX(kind <> 'none'), 1)
	  WHEN MAX(kind = 'covered') THEN 2
	  WHEN MAX(kind = 'scene') THEN 1
	  ELSE 2 END AS level
	FROM (SELECT media_path, CASE
	  WHEN tag_label = 'uncensored' THEN 'none'
	  WHEN tag_label = 'censored' THEN 'unsaid'
	  WHEN tag_label IN ('convenient censoring', 'out-of-frame censoring',
	    'hair censor', 'tail censor', 'steam censor', 'soap censor',
	    'light censor', 'pointless censoring', 'transparent censoring') THEN 'scene'
	  ELSE 'covered' END AS kind
	  FROM media_tag_by_category WHERE tag_label IN ('uncensored', 'censored',
	    'convenient censoring', 'out-of-frame censoring',
	    'hair censor', 'tail censor', 'steam censor', 'soap censor',
	    'light censor', 'pointless censoring', 'transparent censoring',
	    'bar censor', 'mosaic censoring', 'blur censor',
	    'blank censor', 'heart censor', 'novelty censor', 'character censor',
	    'identity censor', 'censored nipples')` + censorLevelGroup

// censorLevelGroup ends censorLevelSQL; a filter on the files goes before it.
const censorLevelGroup = `)
	GROUP BY media_path`

// similarSetsSQL ranks each set: least censored, then most pixels, then the larger file, then the
// shorter path. The join drops files the desktop app removed, which knows
// nothing of this table. src/main/similar-sets.ts holds the same query.
const similarSetsSQL = `SELECT s.set_id, s.media_path, COALESCE(m.hash, ''), COALESCE(m.size, 0), COALESCE(ct.whole, ''), s.look, COALESCE(c.level, 0)
	FROM similar_member s JOIN media m ON m.path = s.media_path
	LEFT JOIN content ct ON ct.id = m.content_id
	LEFT JOIN (` + censorLevelSQL + `) c ON c.media_path = s.media_path
	ORDER BY s.set_id, COALESCE(c.level, 0), COALESCE(m.width, 0) * COALESCE(m.height, 0) DESC,
		COALESCE(m.size, 0) DESC, LENGTH(s.media_path), s.media_path`

// similarBestFirstSQL is the order similarSetsSQL puts a set in, for files of
// any sets: the two have to agree. m is media, and c is censorLevelSQL.
const similarBestFirstSQL = `COALESCE(c.level, 0), COALESCE(m.width, 0) * COALESCE(m.height, 0) DESC,
		COALESCE(m.size, 0) DESC, LENGTH(m.path), m.path`

// SimilarRanks gives every file its place in the order similarSetsSQL puts a
// set in, the best file first. The job forms each set around the file that
// will stand for it, so it has to know that order before there are sets.
func SimilarRanks(ctx context.Context, db *sql.DB) (map[string]int, error) {
	rows, err := db.QueryContext(ctx, `SELECT m.path FROM media m
	LEFT JOIN (`+censorLevelSQL+`) c ON c.media_path = m.path
	ORDER BY `+similarBestFirstSQL)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ranks := map[string]int{}
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		ranks[p] = len(ranks)
	}
	return ranks, rows.Err()
}

// similarNear reads the files that have a look-alike outside their set.
func similarNear(ctx context.Context, db *sql.DB, near *SimilarNear) error {
	rows, err := db.QueryContext(ctx, `SELECT m.path, s.near_id, s.near, COALESCE(c.level, 0) FROM similar_member s
	JOIN media m ON m.path = s.media_path
	LEFT JOIN (`+censorLevelSQL+`) c ON c.media_path = m.path
	WHERE s.near_id > 0 ORDER BY `+similarBestFirstSQL)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var p, text string
		var id, level int
		if err := rows.Scan(&p, &id, &text, &level); err != nil {
			return err
		}
		list := []int{}
		if err := json.Unmarshal([]byte(text), &list); err != nil {
			return fmt.Errorf("the look-alikes of %s: %w", p, err)
		}
		near.Ranks = append(near.Ranks, len(near.Paths))
		near.Paths, near.IDs, near.Lists = append(near.Paths, p), append(near.IDs, id), append(near.Lists, list)
		near.Censored = append(near.Censored, level)
	}
	return rows.Err()
}

// SimilarSets returns every set that still has two files or more.
func SimilarSets(ctx context.Context, db *sql.DB) (SimilarSetsView, error) {
	view := SimilarSetsView{Sets: [][]string{}, Copies: [][]int{}, Matches: [][]int{}, Censored: [][]int{},
		Near: SimilarNear{Paths: []string{}, Ranks: []int{}, IDs: []int{}, Lists: [][]int{}, Censored: []int{}}}
	err := db.QueryRowContext(ctx, `SELECT threshold, run_at FROM similar_state`).Scan(&view.Threshold, &view.RunAt)
	if errors.Is(err, sql.ErrNoRows) {
		return view, nil
	}
	if err != nil {
		return view, err
	}
	if err := similarNear(ctx, db, &view.Near); err != nil {
		return view, err
	}
	rows, err := db.QueryContext(ctx, similarSetsSQL)
	if err != nil {
		return view, err
	}
	defer rows.Close()
	var set []string
	var copies, matches, levels []int
	first := map[contents]int{}
	firstLook := map[look]int{}
	current := int64(-1)
	flush := func() {
		if len(set) > 1 {
			view.Sets = append(view.Sets, set)
			view.Copies = append(view.Copies, copies)
			view.Matches = append(view.Matches, matches)
			view.Censored = append(view.Censored, levels)
		}
		set, copies, matches, levels = nil, nil, nil, nil
		clear(first)
		clear(firstLook)
	}
	for rows.Next() {
		var id int64
		var p string
		var c contents
		var l look
		if err := rows.Scan(&id, &p, &c.hash, &c.size, &c.whole, &l.number, &l.censored); err != nil {
			return view, err
		}
		if id != current {
			flush()
			current = id
		}
		at, seen := first[c]
		if !seen || !c.known() {
			at = len(set)
			first[c] = at
		}
		like, seen := firstLook[l]
		if !seen || l.number == 0 {
			like = len(set)
			firstLook[l] = like
		}
		set, copies, matches = append(set, p), append(copies, at), append(matches, like)
		levels = append(levels, l.censored)
	}
	flush()
	return view, rows.Err()
}

// look is what makes two files of a set a match: the same picture to the scan
// (SameLooks), and the same censor level. At the scan's size a small mosaic
// barely moves the score, and the less censored file must stay in view.
type look struct {
	number   int // 0 before a run recorded it: like no other
	censored int
}

// SameLooks numbers files so that two with the same number look the same:
// their scans are at least minScore alike, directly or through others. A file
// without a scan is like no other, and neither is a GIF, whose scan is one
// frame of an animation.
func SameLooks(paths []string, vecs [][]float32, minScore float32) []int {
	first := make([]int, len(paths))
	for i := range first {
		first[i] = i
	}
	root := func(i int) int {
		for first[i] != i {
			first[i] = first[first[i]]
			i = first[i]
		}
		return i
	}
	still := func(i int) bool { return len(vecs[i]) > 0 && !strings.EqualFold(filepath.Ext(paths[i]), ".gif") }
	for i := range paths {
		if !still(i) {
			continue
		}
		for j := 0; j < i; j++ {
			if a, b := root(i), root(j); a != b && still(j) && embedvec.CosineSim(vecs[i], vecs[j]) >= minScore {
				first[max(a, b)] = min(a, b)
			}
		}
	}
	looks := make([]int, len(paths))
	for i := range paths {
		looks[i] = root(i) + 1
	}
	return looks
}

// CensorLevels gives the level censorLevelSQL finds for each of paths that
// has one of its tags; a path it leaves out counts as 0.
func CensorLevels(ctx context.Context, db *sql.DB, paths []string) (map[string]int, error) {
	levels := map[string]int{}
	if len(paths) == 0 {
		return levels, nil
	}
	args := make([]any, len(paths))
	for i, p := range paths {
		args[i] = p
	}
	rows, err := db.QueryContext(ctx, strings.Replace(censorLevelSQL, censorLevelGroup,
		` AND media_path IN (`+strings.TrimSuffix(strings.Repeat("?,", len(paths)), ",")+`)`+censorLevelGroup, 1), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var p string
		var level int
		if err := rows.Scan(&p, &level); err != nil {
			return nil, err
		}
		if level != 0 {
			levels[p] = level
		}
	}
	return levels, rows.Err()
}

// MatchOf gives, for each of paths that is a copy of one before it or looks
// the same and is censored as much, the first such path. It is the live
// counterpart of Copies and Matches read together.
func MatchOf(ctx context.Context, db *sql.DB, model string, paths []string, minScore float32) (map[string]string, error) {
	copyOf, err := CopyOf(ctx, db, paths)
	if err != nil {
		return nil, err
	}
	stored, err := GetEmbeddingsForPaths(db, model, paths)
	if err != nil {
		return nil, err
	}
	vecs := make([][]float32, len(paths))
	place := make(map[string]int, len(paths))
	for i, p := range paths {
		vecs[i], place[p] = stored[p], i
	}
	censored, err := CensorLevels(ctx, db, paths)
	if err != nil {
		return nil, err
	}
	first := make([]int, len(paths))
	firstLook := map[look]int{}
	for i, n := range SameLooks(paths, vecs, minScore) {
		first[i] = i
		l := look{number: n, censored: censored[paths[i]]}
		if at, seen := firstLook[l]; seen {
			first[i] = first[at]
		} else {
			firstLook[l] = i
		}
		// A copy joins what it is a copy of, whatever its own scan says.
		if of, ok := copyOf[paths[i]]; ok {
			first[i] = min(first[i], first[place[of]])
		}
	}
	out := map[string]string{}
	for i, p := range paths {
		if first[i] != i {
			out[p] = paths[first[i]]
		}
	}
	return out, nil
}

// contents is what the library knows a file's contents by: the hash covers
// the first 3 MB, and whole is the hash of all of it where the file was read
// to the end, which happens when two large files start the same (content.go).
// The entries of one content agree on all three, and two contents with the
// same hash and size differ in whole. An entry that was never identified has
// none, and goes by hash and size as before content numbers. That is enough
// to leave a file out of a view, not to act on.
type contents struct {
	hash  string
	size  int64
	whole string
}

// known is false before the file was hashed; such a file is like no other.
func (c contents) known() bool { return c.hash != "" && c.size > 0 }

// CopyOf gives, for each of paths that has the same contents as one before it,
// the first such path.
func CopyOf(ctx context.Context, db *sql.DB, paths []string) (map[string]string, error) {
	args := make([]any, len(paths))
	for i, p := range paths {
		args[i] = p
	}
	rows, err := db.QueryContext(ctx, `SELECT m.path, COALESCE(m.hash, ''), COALESCE(m.size, 0), COALESCE(ct.whole, '')
		FROM media m LEFT JOIN content ct ON ct.id = m.content_id WHERE m.path IN (`+
		strings.TrimSuffix(strings.Repeat("?,", len(paths)), ",")+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	of := make(map[string]contents, len(paths))
	for rows.Next() {
		var p string
		var c contents
		if err := rows.Scan(&p, &c.hash, &c.size, &c.whole); err != nil {
			return nil, err
		}
		of[p] = c
	}
	first, out := map[contents]string{}, map[string]string{}
	for _, p := range paths {
		c := of[p]
		if !c.known() {
			continue
		}
		if f, seen := first[c]; seen {
			out[p] = f
		} else {
			first[c] = p
		}
	}
	return out, rows.Err()
}
