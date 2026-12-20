package tasks

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stevecastle/shrike/embedindex"
	"github.com/stevecastle/shrike/media"
	"github.com/stevecastle/shrike/media/mediatest"
)

// entries adds entries that all hold one content.
func entries(t *testing.T, db *sql.DB, paths ...string) {
	t.Helper()
	res, err := db.Exec(`INSERT INTO content (size, head) VALUES (5, ?)`, paths[0])
	if err != nil {
		t.Fatal(err)
	}
	content, _ := res.LastInsertId()
	for _, p := range paths {
		if _, err := db.Exec(`INSERT INTO media (path, content_id, seen_size, seen_mtime) VALUES (?, ?, 5, 1)`, p, content); err != nil {
			t.Fatal(err)
		}
	}
}

func tagsOf(t *testing.T, db *sql.DB, path string) string {
	t.Helper()
	rows, err := db.Query(`SELECT category_label || ':' || tag_label FROM media_tag_by_category WHERE media_path = ? ORDER BY 1`, path)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var tags []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		tags = append(tags, s)
	}
	return strings.Join(tags, " ")
}

func TestACopyGetsWhatItsContentAlreadyHas(t *testing.T) {
	mediatest.BothLayouts(t, func(t *testing.T, db *sql.DB) {
		entries(t, db, "/a.png", "/b.png", "/c.png")
		results(t, db, "/a.png")
		if _, err := db.Exec(`INSERT INTO person (name, created_at) VALUES ('Ada', 1)`); err != nil {
			t.Fatal(err)
		}
		var face int64
		if err := db.QueryRow(`SELECT id FROM face WHERE media_path = '/a.png'`).Scan(&face); err != nil {
			t.Fatal(err)
		}
		if err := media.AssignFace(db, face, 1, "auto"); err != nil {
			t.Fatal(err)
		}
		// c wrote its own description, and nobody looked for faces in it yet.
		if _, err := db.Exec(`UPDATE media SET description = 'mine' WHERE path = '/c.png'`); err != nil {
			t.Fatal(err)
		}
		// The fingerprint of the model in use is the one that is counted.
		model := ActiveEmbedModel().ID
		if _, err := db.Exec(`UPDATE media_embedding SET model = ?`, model); err != nil {
			t.Fatal(err)
		}
		SetVectorIndexForModel(embedindex.New(), model)
		t.Cleanup(func() { SetVectorIndex(nil) })
		told := map[string]int{}
		SetProgressNotifier(func(kind string, n int) { told[kind] += n })
		t.Cleanup(func() { SetProgressNotifier(func(string, int) {}) })

		for _, p := range []string{"/b.png", "/c.png"} {
			if err := attachResults(db, p, allSharedResults(model)); err != nil {
				t.Fatal(err)
			}
		}
		want := resultState{suggested: 1, embeddings: 1, faces: 1, scans: 1, hasSize: true, described: true}
		for _, p := range []string{"/b.png", "/c.png"} {
			if got := resultsOf(t, db, p); got != want {
				t.Errorf("%s: %+v, want %+v", p, got, want)
			}
		}
		if got := tagsOf(t, db, "/b.png"); got != "People:Ada Suggested:cat" {
			t.Errorf("b's tags: %s", got)
		}
		var person int64
		var by string
		if err := db.QueryRow(`SELECT person_id, assigned_by FROM face WHERE media_path = '/b.png'`).Scan(&person, &by); err != nil || person != 1 || by != "auto" {
			t.Errorf("b's face belongs to %d by %q (%v)", person, by, err)
		}
		var mine, copied string
		if err := db.QueryRow(`SELECT (SELECT description FROM media WHERE path = '/c.png'), (SELECT description FROM media WHERE path = '/b.png')`).Scan(&mine, &copied); err != nil || mine != "mine" || copied != "a cat" {
			t.Errorf("descriptions %q and %q (%v)", mine, copied, err)
		}
		// Found by a similar search at once, and counted on the home page.
		if hits, ok := indexSearch(model, []float32{1, 0}, 5, nil, embedindex.ScoreDefault); !ok || len(hits) != 2 {
			t.Errorf("the search index holds %d of the 2 copies", len(hits))
		}
		if told[ProgressEmbedding] != 2 || told[ProgressFaces] != 2 || told[ProgressDimensions] != 2 || told[ProgressTags] != 2 || told[ProgressDescription] != 1 {
			t.Errorf("counted %v", told)
		}
		// Again changes nothing.
		before := tagsOf(t, db, "/b.png")
		if err := attachResults(db, "/b.png", allSharedResults(model)); err != nil || tagsOf(t, db, "/b.png") != before || resultsOf(t, db, "/b.png") != want {
			t.Errorf("a second time: %v, %s, %+v", err, tagsOf(t, db, "/b.png"), resultsOf(t, db, "/b.png"))
		}
	})
}

func TestAnEntrySharesItsResultsWithItsCopies(t *testing.T) {
	mediatest.BothLayouts(t, func(t *testing.T, db *sql.DB) {
		entries(t, db, "/a.png", "/b.png", "/named.png")
		entries(t, db, "/other.png")
		for _, p := range []string{"/a.png", "/b.png", "/named.png"} {
			results(t, db, p)
		}
		// b and named have older results; in named somebody said who the face is.
		if _, err := db.Exec(`INSERT INTO category (label) VALUES ('X');
			UPDATE media_tag_by_category SET tag_label = 'dog' WHERE media_path IN ('/b.png', '/named.png') AND category_label = 'Suggested';
			UPDATE face SET bbox_x = 0.5 WHERE media_path <> '/a.png';
			INSERT INTO person (name, created_at) VALUES ('Ada', 1);
			UPDATE face SET person_id = 1, assigned_by = 'user' WHERE media_path = '/named.png'`); err != nil {
			t.Fatal(err)
		}
		var told []int64
		kinds := []sharedResult{suggestedTagsResult(), facesResult(func(model string, ids []int64) { told = append(told, ids...) })}
		box := func(path string) (x float64) {
			if err := db.QueryRow(`SELECT bbox_x FROM face WHERE media_path = ?`, path).Scan(&x); err != nil {
				t.Fatal(err)
			}
			return x
		}

		if err := shareResults(db, "/a.png", kinds, false); err != nil {
			t.Fatal(err)
		}
		if got := tagsOf(t, db, "/b.png"); got != "General:mine Suggested:dog" || box("/b.png") != 0.5 {
			t.Errorf("without Overwrite b has %s and a face at %v", got, box("/b.png"))
		}
		if err := shareResults(db, "/a.png", kinds, true); err != nil {
			t.Fatal(err)
		}
		if got := tagsOf(t, db, "/b.png"); got != "General:mine Suggested:cat" || box("/b.png") != 0 {
			t.Errorf("with Overwrite b has %s and a face at %v", got, box("/b.png"))
		}
		if got := tagsOf(t, db, "/named.png"); got != "General:mine Suggested:cat" || box("/named.png") != 0.5 {
			t.Errorf("with Overwrite named has %s and a face at %v", got, box("/named.png"))
		}
		// The Faces step hears of the one face that was stored: b's new one.
		var now int64
		if err := db.QueryRow(`SELECT id FROM face WHERE media_path = '/b.png'`).Scan(&now); err != nil || len(told) != 1 || told[0] != now {
			t.Errorf("told of the faces %v; b's is %d (%v)", told, now, err)
		}
		if got := resultsOf(t, db, "/other.png"); got != (resultState{}) {
			t.Errorf("an entry of another content got %+v", got)
		}
	})
}

// tagStep is a model step for tests: it gives a file one Suggested tag, a new
// one on every call, and counts the calls.
func tagStep(t *testing.T, db *sql.DB) *atomic.Int64 {
	t.Helper()
	calls := &atomic.Int64{}
	registerTestOp(t, "test-tag", func(op *ItemOp) {
		op.Prepare = func(run *ItemRun) (*ItemProcessor, error) {
			return &ItemProcessor{
				Shares:       []sharedResult{suggestedTagsResult()},
				SkipExisting: func(path string) (bool, error) { return hasSuggestedTags(db, path) },
				Process: func(ctx context.Context, path, _ string) (*ItemCommit, error) {
					label := fmt.Sprintf("tag-%d", calls.Add(1))
					return &ItemCommit{Commit: func() error {
						if run.Overwrite {
							if err := removeSuggestedTagsForFile(db, path); err != nil {
								return err
							}
						}
						return insertTagsForFile(db, path, []TagInfo{{Label: label, Category: suggestedCategory}})
					}}, nil
				},
			}, nil
		}
	})
	return calls
}

func TestProcessWorksOncePerContent(t *testing.T) {
	mediatest.BothLayouts(t, func(t *testing.T, db *sql.DB) {
		if _, err := db.Exec(`INSERT INTO category (label) VALUES ('Suggested')`); err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		var same []string
		for i := range 6 {
			same = append(same, libraryFile(t, db, filepath.Join(dir, fmt.Sprintf("same-%d.png", i)), fileBytes(1, 5000)))
		}
		other := libraryFile(t, db, filepath.Join(dir, "other.png"), fileBytes(2, 5000))
		calls := tagStep(t, db)
		each := registerTestOp(t, "test-each")

		// Hash is listed last and still goes first: the others need its answer.
		log := runOps(t, db, "test-tag,test-each,hash", []string{"--workers=4"}, append(same, other)...)
		if calls.Load() != 2 {
			t.Errorf("the model ran %d times for 2 contents\n%s", calls.Load(), log)
		}
		first := tagsOf(t, db, same[0])
		for _, p := range append(same, other) {
			if got := tagsOf(t, db, p); !strings.HasPrefix(got, "Suggested:tag-") || (p != other) != (got == first) {
				t.Errorf("%s has %q; the copies have %q", filepath.Base(p), got, first)
			}
		}
		// A step whose result belongs to the entry still visits every one.
		if n := countStored(each); n != 7 {
			t.Errorf("the per-entry step ran for %d of 7", n)
		}

		// With Overwrite it is once per content again, and every copy gets the new result.
		runOps(t, db, "test-tag", []string{"--overwrite", "--workers=4"}, append(same, other)...)
		if calls.Load() != 4 {
			t.Errorf("with Overwrite the model has run %d times in all, want 4", calls.Load())
		}
		again := tagsOf(t, db, same[0])
		for _, p := range same {
			if got := tagsOf(t, db, p); got != again || got == first {
				t.Errorf("after Overwrite %s has %q; the first has %q, and had %q", filepath.Base(p), got, again, first)
			}
		}
	})
}

// A copy that turns up later takes what its content has, and no model runs.
func TestProcessGivesALateCopyItsContentsResults(t *testing.T) {
	db := mediatest.NewLibrary(t, true)
	if _, err := db.Exec(`INSERT INTO category (label) VALUES ('Suggested')`); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	a := libraryFile(t, db, filepath.Join(dir, "a.png"), fileBytes(1, 5000))
	calls := tagStep(t, db)
	runOps(t, db, "hash,test-tag", nil, a)
	b := libraryFile(t, db, filepath.Join(dir, "b.png"), fileBytes(1, 5000))
	q, j := newItemOpsJob(t, db, "process", []string{"--ops=hash,test-tag"}, b)
	if err := processTask(j, q, nil); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 || tagsOf(t, db, b) != tagsOf(t, db, a) || tagsOf(t, db, b) == "" {
		t.Errorf("%d call(s); a has %q, b has %q", calls.Load(), tagsOf(t, db, a), tagsOf(t, db, b))
	}
	// It counts as done, and goes on to the next node of a workflow.
	if out := q.GetJob(j.ID).OutputFiles; len(out) != 1 || out[0] != b {
		t.Errorf("output files %v", out)
	}
}

// An entry whose file was changed and left as it is (identify.go) still
// carries the number of its old bytes. What is worked out from its new bytes
// stays with it, and it takes nothing from the entries with the old ones.
func TestAChangedFileSharesNothingWithItsOldCopies(t *testing.T) {
	db := mediatest.NewLibrary(t, true)
	if _, err := db.Exec(`INSERT INTO category (label) VALUES ('Suggested')`); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	a := libraryFile(t, db, filepath.Join(dir, "a.png"), fileBytes(1, 5000))
	b := libraryFile(t, db, filepath.Join(dir, "b.png"), fileBytes(1, 5000))
	c := libraryFile(t, db, filepath.Join(dir, "c.png"), fileBytes(1, 5000))
	calls := tagStep(t, db)
	runOps(t, db, "hash,test-tag", nil, a, b)
	old := tagsOf(t, db, b)
	if calls.Load() != 1 || old == "" {
		t.Fatalf("%d call(s), b has %q", calls.Load(), old)
	}
	// a and c get other bytes; c has no tags yet.
	runOps(t, db, "hash", nil, c)
	for _, p := range []string{a, c} {
		if err := os.WriteFile(p, fileBytes(9, 6000), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runOps(t, db, "test-tag", []string{"--overwrite"}, a)
	if got := tagsOf(t, db, b); got != old {
		t.Errorf("b holds the old bytes and now has %q, had %q", got, old)
	}
	if got := tagsOf(t, db, a); got == old || got == "" {
		t.Errorf("a was worked on again and has %q", got)
	}
	runOps(t, db, "test-tag", nil, c)
	if got := tagsOf(t, db, c); got == old || got == "" || calls.Load() != 3 {
		t.Errorf("c has %q after %d call(s); the old bytes' tags are %q", got, calls.Load(), old)
	}
	// What a and c have now is of other bytes than their number stands for,
	// so they lose it, and a later copy of the old bytes takes b's tags.
	if ea, ec := entryOf(t, db, a), entryOf(t, db, c); ea.content != 0 || ec.content != 0 {
		t.Errorf("a still has content %d, c %d", ea.content, ec.content)
	}
	d := libraryFile(t, db, filepath.Join(dir, "0.png"), fileBytes(1, 5000))
	runOps(t, db, "hash,test-tag", nil, d)
	if got := tagsOf(t, db, d); got != old || calls.Load() != 3 {
		t.Errorf("a new copy of the old bytes has %q after %d call(s), want %q from b", got, calls.Load(), old)
	}
}
