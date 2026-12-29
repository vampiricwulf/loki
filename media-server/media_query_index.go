package main

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"
	"sync/atomic"

	"github.com/stevecastle/shrike/media"
	"github.com/stevecastle/shrike/tagindex"
)

// libraryIndex is the search index of the open library, nil before one is
// started.
var libraryIndex atomic.Pointer[tagindex.Index]

// startLibraryIndex replaces the search index with one for db.
func startLibraryIndex(db *sql.DB) {
	stopLibraryIndex()
	libraryIndex.Store(tagindex.Start(db))
}

func stopLibraryIndex() {
	if x := libraryIndex.Swap(nil); x != nil {
		x.Close()
	}
}

// isOpenLibrary reports whether db is the database file at path.
func isOpenLibrary(ctx context.Context, db *sql.DB, path string) bool {
	var file string
	if err := db.QueryRowContext(ctx, `SELECT file FROM pragma_database_list WHERE name = 'main'`).Scan(&file); err != nil {
		return false
	}
	a, err := os.Stat(file)
	if err != nil {
		return false
	}
	b, err := os.Stat(path)
	return err == nil && os.SameFile(a, b)
}

// errNotIndexed means the query has to go to the database.
var errNotIndexed = errors.New("the search index can't answer this query")

// indexRow is one result: a file, and the tag row that SQL would have joined.
type indexRow struct {
	file  *tagindex.File
	tag   *tagindex.Tag // nil for a query no tag drives
	label string
}

// indexMediaQuery answers BuildMediaQuery's queries from the search index: the
// same rows, in path order except for files added since the server started.
// media_query.go is the definition; media_query_index_test.go holds this to it.
func indexMediaQuery(ctx context.Context, db *sql.DB, predicates []Predicate, mode string) ([]indexRow, error) {
	x := libraryIndex.Load()
	if x == nil || x.DB() != db {
		return nil, errNotIndexed
	}
	valid := []Predicate{}
	for _, p := range predicates {
		if p.Value != "" {
			valid = append(valid, p)
		}
	}
	labels := make([][]string, len(valid))
	for i, p := range valid {
		if !indexable(p, mode) {
			return nil, errNotIndexed
		}
		var err error
		if labels[i], err = indexLabels(ctx, db, p); err != nil {
			return nil, err
		}
	}
	if !x.Refresh(ctx) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return nil, errNotIndexed
	}
	var rows []indexRow
	err := error(nil)
	x.Read(func(v tagindex.View) { rows, err = (&indexQuery{v, valid, labels}).run(mode) })
	return rows, err
}

// indexable: the index holds what the predicate looks at.
func indexable(p Predicate, mode string) bool {
	switch p.Type {
	case "tag", "tagword", "title", "term", "category", "similar", "visual", "clip", "face":
		return true
	case "orientation":
		// Outside the search line, excluding one also drops the files of unknown
		// size, by SQL's rules for NULL.
		return mode == "LINE" || !p.Exclude
	case "path":
		// Only the search line reads % and _ as themselves.
		return mode == "LINE" || !strings.ContainsAny(p.Value, "%_")
	}
	return false
}

// indexLabels is the labels the predicate stands for.
func indexLabels(ctx context.Context, db *sql.DB, p Predicate) ([]string, error) {
	var query string
	var args []any
	switch {
	case p.Type == "term":
		query, args = media.TagWordLabelsSQL(p.Value, "")
	case p.Type == "tagword":
		query, args = media.TagWordLabelsSQL(p.Value, p.Namespace)
	case p.Type == "tag" && (p.Namespace != "" || p.Unresolved):
		query, args = media.TagExactLabelsSQL(p.Value, p.Namespace)
	case p.Type == "tag":
		return []string{p.Value}, nil
	default:
		return nil, nil
	}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	labels := []string{}
	for rows.Next() {
		var label string
		if err := rows.Scan(&label); err != nil {
			return nil, err
		}
		labels = append(labels, label)
	}
	return labels, rows.Err()
}

type indexQuery struct {
	v      tagindex.View
	preds  []Predicate
	labels [][]string
}

// matches is the files a predicate selects, its exclusion included.
func (q *indexQuery) matches(i int) (*tagindex.Set, error) {
	p := q.preds[i]
	var set *tagindex.Set
	switch p.Type {
	case "tag", "tagword":
		set = q.v.Tagged(q.labels[i]...)
	case "term":
		set = q.v.Tagged(q.labels[i]...)
		set.Or(q.title(p.Value))
	case "title":
		set = q.title(p.Value)
	case "category":
		var ok bool
		if set, ok = q.v.InCategory(p.Value); !ok {
			return nil, errNotIndexed
		}
	case "path":
		m := tagindex.NewMatcher(p.Value, false)
		set = q.v.Where(func(f *tagindex.File) bool { return m.In(f.Path) })
	case "orientation":
		want := strings.ToLower(p.Value)
		set = q.v.Where(func(f *tagindex.File) bool {
			return f.Width > 0 && f.Height > 0 && orientationOf(f) == want
		})
	case "similar", "visual", "clip", "face":
		set = q.v.Paths(p.Resolved)
	default:
		return nil, errNotIndexed
	}
	if p.Exclude {
		rest := q.v.All()
		rest.AndNot(set)
		return rest, nil
	}
	return set, nil
}

func orientationOf(f *tagindex.File) string {
	switch {
	case f.Width > f.Height:
		return "landscape"
	case f.Width < f.Height:
		return "portrait"
	}
	return "square"
}

func (q *indexQuery) title(value string) *tagindex.Set {
	m := tagindex.NewMatcher(value, true)
	return q.v.Where(func(f *tagindex.File) bool { return m.In(tagindex.Name(f.Path)) })
}

func (q *indexQuery) run(mode string) ([]indexRow, error) {
	if len(q.preds) == 0 {
		return q.rows(q.v.All(), "", false), nil
	}
	if mode == "LINE" {
		return q.line()
	}
	ops := []string{} // ops[i] joins preds[i+1] to the running result
	same := func(op string) bool {
		for _, o := range ops {
			if o != op {
				return false
			}
		}
		return true
	}
	allTags := true
	for i, p := range q.preds {
		allTags = allTags && isIncludeTag(p)
		if i == 0 {
			continue
		}
		op := p.Join
		if op != "AND" && op != "OR" {
			op = "AND"
			if mode == "OR" {
				op = "OR"
			}
		}
		ops = append(ops, op)
	}
	if len(ops) > 0 && same("OR") && allTags {
		// A file comes up once for each tag it has, as in SQL.
		rows := []indexRow{}
		seen := map[string]bool{}
		for _, p := range q.preds {
			if !seen[p.Value] {
				seen[p.Value] = true
				rows = append(rows, q.rows(q.v.Tagged(p.Value), p.Value, false)...)
			}
		}
		return rows, nil
	}
	set, err := q.matches(0)
	if err != nil {
		return nil, err
	}
	for i, op := range ops {
		next, err := q.matches(i + 1)
		if err != nil {
			return nil, err
		}
		if op == "OR" {
			set.Or(next)
		} else {
			set.And(next)
		}
	}
	return q.rows(set, q.driver(false), !same("AND")), nil
}

// driver is the tag whose rows come with the files. The search line passes over
// tags marked Any; elsewhere the mark means nothing.
func (q *indexQuery) driver(line bool) string {
	for _, p := range q.preds {
		if isIncludeTag(p) && !(line && p.Any) {
			return p.Value
		}
	}
	return ""
}

func (q *indexQuery) line() ([]indexRow, error) {
	set := q.v.All()
	var anyOf *tagindex.Set
	onlyAnyTags, first := true, ""
	for i, p := range q.preds {
		m, err := q.matches(i)
		if err != nil {
			return nil, err
		}
		if !p.Any || p.Exclude {
			onlyAnyTags = false
			set.And(m)
			continue
		}
		onlyAnyTags = onlyAnyTags && isIncludeTag(p)
		if first == "" {
			first = p.Value
		}
		if anyOf == nil {
			anyOf = m
		} else {
			anyOf.Or(m)
		}
	}
	if anyOf != nil {
		set.And(anyOf)
	}
	if !onlyAnyTags {
		return q.rows(set, q.driver(true), false), nil
	}
	if len(q.preds) == 1 {
		return q.rows(set, first, false), nil
	}
	// One row per file, with one of its tags.
	rows := make([]indexRow, 0, set.GetCardinality())
	done := tagindex.Set{}
	for _, p := range q.preds {
		mine := q.v.Tagged(p.Value)
		mine.AndNot(&done)
		done.Or(mine)
		for it := mine.Iterator(); it.HasNext(); {
			id := it.Next()
			rows = append(rows, indexRow{q.v.File(id), &q.v.Tags(p.Value, id)[0], p.Value})
		}
	}
	return rows, nil
}

// rows lists the files with the label's tag rows. left keeps the files that
// don't have the label, as the LEFT JOIN of a media scan does.
func (q *indexQuery) rows(set *tagindex.Set, label string, left bool) []indexRow {
	rows := make([]indexRow, 0, set.GetCardinality())
	var has *tagindex.Set
	if left && label != "" {
		has = q.v.Tagged(label)
	}
	for it := set.Iterator(); it.HasNext(); {
		id := it.Next()
		f := q.v.File(id)
		if label == "" || (has != nil && !has.Contains(id)) {
			rows = append(rows, indexRow{file: f})
			continue
		}
		tags := q.v.Tags(label, id)
		for i := range tags {
			rows = append(rows, indexRow{f, &tags[i], label})
		}
	}
	return rows
}

// item is the row as the library list sends it, see mtimeMsSQL.
func (r indexRow) item() mediaItemJSON {
	f := r.file
	it := mediaItemJSON{Path: f.Path, ModifiedMs: f.Mtime, MtimeMs: f.Mtime}
	if f.HasElo() {
		it.Elo = &f.Elo
	}
	wide := func(has bool, v int32) *int64 {
		if !has {
			return nil
		}
		w := int64(v)
		return &w
	}
	it.Height, it.Width, it.Battles = wide(f.HasHeight(), f.Height), wide(f.HasWidth(), f.Width), wide(f.HasBattles(), f.Battles)
	if r.tag != nil {
		it.Weight, it.TagLabel, it.TimeStamp = nullF(r.tag.Weight), &r.label, nullF(r.tag.Time)
		if !f.HasMtime() {
			it.MtimeMs = r.tag.Created
			if r.tag.Created < 100000000000 {
				it.MtimeMs *= 1000
			}
		}
	}
	return it
}
