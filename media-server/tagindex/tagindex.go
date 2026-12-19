// Package tagindex keeps in memory what a library search reads: the list
// columns of every file, and for each tag the set of files that have it.
// Combining sets takes well under a millisecond, and nothing is read from the
// database to send the result.
//
// The database stays the only real copy. Triggers note the path of every file
// whose row or tags change, whichever program changes it, and Refresh reads
// those files again before a search uses the index.
package tagindex

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/RoaringBitmap/roaring/v2"

	"github.com/stevecastle/shrike/media"
)

// Set is a set of files by their number in the index.
type Set = roaring.Bitmap

// File is one media row. A File is never changed once it is in the index: a
// changed row gets a new one, so a search can keep reading the ones it found.
type File struct {
	Path                   string
	Elo                    float64
	Mtime                  int64
	Height, Width, Battles int32
	has                    uint8
}

const (
	hasElo = 1 << iota
	hasMtime
	hasHeight
	hasWidth
	hasBattles
)

func (f *File) HasElo() bool     { return f.has&hasElo != 0 }
func (f *File) HasMtime() bool   { return f.has&hasMtime != 0 }
func (f *File) HasHeight() bool  { return f.has&hasHeight != 0 }
func (f *File) HasWidth() bool   { return f.has&hasWidth != 0 }
func (f *File) HasBattles() bool { return f.has&hasBattles != 0 }

// Tag is one row of media_tag_by_category, without its file and label.
type Tag struct {
	Weight, Time sql.NullFloat64
	// Created is created_at as stored: seconds or milliseconds, 0 for none.
	Created int64
}

// plainTag is what nearly every row holds: an assignment by a tagging job.
var plainTag = Tag{Time: sql.NullFloat64{Valid: true}}

type label struct {
	files      *Set
	categories []string
	// rows holds the assignments that plainTag doesn't describe.
	rows map[uint32][]Tag
}

// maxChanges is how many changed rows are read one by one. Past it, reading
// everything again is quicker.
const maxChanges = 20_000

const pollEvery = 2 * time.Second

// Index is the search index of one library.
type Index struct {
	db   *sql.DB
	stop context.CancelFunc
	done chan struct{}

	compact bool // the library's layout, see media/compact.go

	// refreshing serialises everything that reads the database.
	refreshing sync.Mutex
	conn       *sql.Conn
	version    int64 // PRAGMA data_version at the last refresh
	seq        int64 // the last change that was read

	mu     sync.RWMutex
	ready  bool
	files  []*File
	sorted int // files[:sorted] are in path order
	added  map[string]uint32
	all    *Set
	labels map[string]*label
	// strays are tagged paths without a media row. SQL has its own answers for
	// those, so the index isn't used while there are any.
	strays map[string]bool
}

// schema records changed files. Each trigger leaves out a path that the newest
// entry already names, so tagging one file with forty tags adds one entry;
// Refresh therefore always reads the newest entry again.
func schema(compact bool) []string {
	note := func(name, when, path string) string {
		return `CREATE TRIGGER IF NOT EXISTS search_change_` + name + ` AFTER ` + when + ` BEGIN
			INSERT INTO search_change (path) SELECT ` + path + `
			WHERE ` + path + ` IS NOT (SELECT path FROM search_change ORDER BY seq DESC LIMIT 1); END`
	}
	const mediaCols = "path, elo, height, width, mtime, battles"
	tags := []string{
		note("tag_insert", "INSERT ON media_tag_by_category", "NEW.media_path"),
		note("tag_delete", "DELETE ON media_tag_by_category", "OLD.media_path"),
		note("tag_update", "UPDATE ON media_tag_by_category", "NEW.media_path"),
		note("tag_rename", "UPDATE OF media_path ON media_tag_by_category WHEN OLD.media_path IS NOT NEW.media_path", "OLD.media_path"),
	}
	if compact {
		// The tag table is a view there (media/compact.go), and only INSTEAD OF
		// triggers can be on a view. A deleted file has no path any more, which
		// is fine: the trigger on media notes it.
		const before, now = "(SELECT path FROM media WHERE id = OLD.file_id)", "(SELECT path FROM media WHERE id = NEW.file_id)"
		tags = []string{
			note("tag_insert", "INSERT ON file_tag", now),
			note("tag_delete", "DELETE ON file_tag", before),
			note("tag_update", "UPDATE ON file_tag", now),
			note("tag_rename", "UPDATE OF file_id ON file_tag WHEN OLD.file_id <> NEW.file_id", before),
		}
	}
	return append(tags,
		`CREATE TABLE IF NOT EXISTS search_change (seq INTEGER PRIMARY KEY AUTOINCREMENT, path TEXT)`,
		// There is always a newest entry, so one that is missing means another
		// program cleared the list.
		`INSERT INTO search_change (path) SELECT '' WHERE NOT EXISTS (SELECT 1 FROM search_change)`,
		note("media_insert", "INSERT ON media", "NEW.path"),
		note("media_delete", "DELETE ON media", "OLD.path"),
		note("media_update", "UPDATE OF "+mediaCols+" ON media", "NEW.path"),
		note("media_rename", "UPDATE OF path ON media WHEN OLD.path IS NOT NEW.path", "OLD.path"),
	)
}

// Start begins reading the library in the background and keeps the index
// current until Close. Searches go to the database until it is ready.
func Start(db *sql.DB) *Index {
	ctx, cancel := context.WithCancel(context.Background())
	x := &Index{db: db, stop: cancel, done: make(chan struct{})}
	go func() {
		defer close(x.done)
		tick := time.NewTicker(pollEvery)
		defer tick.Stop()
		var lastErr string
		for {
			if err := x.poll(ctx); err != nil && ctx.Err() == nil && err.Error() != lastErr {
				lastErr = err.Error()
				log.Printf("search index: %v (searches use the database)", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()
	return x
}

// Close stops the background work. Call it before closing the database.
func (x *Index) Close() {
	x.stop()
	<-x.done
	x.refreshing.Lock()
	defer x.refreshing.Unlock()
	if x.conn != nil {
		_ = x.conn.Close()
		x.conn = nil
	}
	x.mu.Lock()
	x.ready = false
	x.mu.Unlock()
}

// DB is the database the index belongs to.
func (x *Index) DB() *sql.DB { return x.db }

func (x *Index) poll(ctx context.Context) error {
	x.refreshing.Lock()
	defer x.refreshing.Unlock()
	if x.conn == nil {
		conn, err := x.db.Conn(ctx)
		if err != nil {
			return err
		}
		x.conn = conn
	}
	if !x.isReady() {
		var err error
		if x.compact, err = media.IsCompact(x.db); err != nil {
			return err
		}
		for _, s := range schema(x.compact) {
			if _, err := x.db.ExecContext(ctx, s); err != nil {
				return fmt.Errorf("noting changes: %w", err)
			}
		}
		start := time.Now()
		if err := x.build(ctx); err != nil {
			return err
		}
		log.Printf("search index: %d files and %d tags read in %s", len(x.files), len(x.labels), time.Since(start).Round(100*time.Millisecond))
	} else if err := x.refresh(ctx); err != nil {
		return err
	}
	return x.trim(ctx)
}

func (x *Index) isReady() bool {
	x.mu.RLock()
	defer x.mu.RUnlock()
	return x.ready
}

// trim drops the entries already read, now and then.
func (x *Index) trim(ctx context.Context) error {
	if !x.isReady() {
		return nil
	}
	var first sql.NullInt64
	if err := x.conn.QueryRowContext(ctx, `SELECT MIN(seq) FROM search_change`).Scan(&first); err != nil {
		return err
	}
	if x.seq-first.Int64 < 1000 {
		return nil
	}
	_, err := x.db.ExecContext(ctx, `DELETE FROM search_change WHERE seq < ?`, x.seq)
	return err
}

// Refresh brings the index up to date with everything committed so far, and
// reports whether it can answer searches.
func (x *Index) Refresh(ctx context.Context) bool {
	if !x.isReady() {
		return false
	}
	x.refreshing.Lock()
	defer x.refreshing.Unlock()
	if x.conn == nil {
		return false
	}
	if err := x.refresh(ctx); err != nil {
		if ctx.Err() == nil {
			log.Printf("search index: %v", err)
		}
		return false
	}
	x.mu.RLock()
	defer x.mu.RUnlock()
	return x.ready && len(x.strays) == 0
}

func (x *Index) unready() {
	x.mu.Lock()
	x.ready = false
	x.mu.Unlock()
}

// read runs fn in a read transaction when something was committed since the
// last one.
func (x *Index) read(ctx context.Context, always bool, fn func(tx *sql.Tx) error) error {
	var version int64
	// Read before the transaction starts: a commit in between only means that
	// the next refresh looks again.
	if err := x.conn.QueryRowContext(ctx, `PRAGMA data_version`).Scan(&version); err != nil {
		return err
	}
	if version == x.version && !always {
		return nil
	}
	tx, err := x.conn.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	x.version = version
	return nil
}

func (x *Index) refresh(ctx context.Context) error {
	return x.read(ctx, false, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT seq, path FROM search_change WHERE seq >= ? ORDER BY seq LIMIT ?`, x.seq, maxChanges+1)
		if err != nil {
			return err
		}
		defer rows.Close()
		changed := map[string]bool{}
		n, last := 0, x.seq
		for rows.Next() {
			var path sql.NullString
			if err := rows.Scan(&last, &path); err != nil {
				return err
			}
			if n++; n == 1 && last != x.seq {
				n = maxChanges + 1 // cleared by someone else: no telling what it held
				break
			}
			if path.Valid {
				changed[path.String] = true
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		rows.Close()
		if n == 0 || n > maxChanges {
			x.unready() // the next poll reads everything again
			return nil
		}
		if err := x.apply(ctx, tx, changed); err != nil {
			return err
		}
		x.seq = last
		return nil
	})
}

const fileColumns = `elo, mtime, height, width, battles`

func scanFile(path string, scan func(...any) error, before ...any) (*File, error) {
	var elo sql.NullFloat64
	var mtime sql.NullInt64
	var height, width, battles sql.NullInt32
	if err := scan(append(before, &elo, &mtime, &height, &width, &battles)...); err != nil {
		return nil, err
	}
	f := &File{Path: path, Elo: elo.Float64, Mtime: mtime.Int64, Height: height.Int32, Width: width.Int32, Battles: battles.Int32}
	for _, c := range []struct {
		valid bool
		bit   uint8
	}{{elo.Valid, hasElo}, {mtime.Valid, hasMtime}, {height.Valid, hasHeight}, {width.Valid, hasWidth}, {battles.Valid, hasBattles}} {
		if c.valid {
			f.has |= c.bit
		}
	}
	return f, nil
}

func (x *Index) build(ctx context.Context) error {
	return x.read(ctx, true, func(tx *sql.Tx) error {
		var seq int64
		if err := tx.QueryRowContext(ctx, `SELECT MAX(seq) FROM search_change`).Scan(&seq); err != nil {
			return err
		}
		n := &Index{added: map[string]uint32{}, all: roaring.New(), labels: map[string]*label{}, strays: map[string]bool{}}

		number := "0"
		if x.compact {
			number = "id"
		}
		rows, err := tx.QueryContext(ctx, `SELECT path, `+number+`, `+fileColumns+` FROM media WHERE path IS NOT NULL ORDER BY path`)
		if err != nil {
			return err
		}
		defer rows.Close()
		byNumber := map[int64]uint32{} // compact: media.id to number in the index
		for rows.Next() {
			var path string
			var number int64
			f, err := scanFile("", rows.Scan, &path, &number)
			if err != nil {
				return err
			}
			f.Path = path
			if x.compact {
				byNumber[number] = uint32(len(n.files))
			}
			n.files = append(n.files, f)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		n.sorted = len(n.files)
		n.all.AddRange(0, uint64(len(n.files)))

		if x.compact {
			err = n.readCompactTags(ctx, tx, byNumber)
		} else {
			err = n.readTags(ctx, tx)
		}
		if err != nil {
			return err
		}

		x.mu.Lock()
		x.files, x.sorted, x.added, x.all, x.labels, x.strays = n.files, n.sorted, n.added, n.all, n.labels, n.strays
		x.ready = true
		x.mu.Unlock()
		x.seq = seq
		// What it took to read was most of the memory, and isn't needed again.
		byNumber = nil
		runtime.GC()
		return nil
	})
}

// readTags fills an index that has its files already.
func (n *Index) readTags(ctx context.Context, tx *sql.Tx) error {
	ids := make(map[string]uint32, len(n.files))
	for i, f := range n.files {
		ids[f.Path] = uint32(i)
	}
	rows, err := tx.QueryContext(ctx, `SELECT tag_label, media_path, weight, time_stamp, created_at FROM media_tag_by_category
			WHERE tag_label IS NOT NULL AND media_path IS NOT NULL ORDER BY tag_label, media_path`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var name, path sql.RawBytes
	var cur *label
	var curName string
	var found []uint32
	finish := func() {
		if cur != nil {
			cur.files.AddMany(found)
			cur.files.RunOptimize()
			found = found[:0]
		}
	}
	for count := 0; rows.Next(); count++ {
		if count%100_000 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		var tag Tag
		var created sql.NullInt64
		if err := rows.Scan(&name, &path, &tag.Weight, &tag.Time, &created); err != nil {
			return err
		}
		tag.Created = created.Int64
		if cur == nil || string(name) != curName {
			finish()
			curName = string(name)
			cur = n.label(curName)
		}
		id, ok := ids[string(path)]
		if !ok {
			n.strays[string(path)] = true
			continue
		}
		again := len(found) > 0 && found[len(found)-1] == id
		if !again {
			found = append(found, id)
		}
		cur.add(id, n.files[id], tag, again)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	finish()

	rows, err = tx.QueryContext(ctx, `SELECT DISTINCT tag_label, category_label FROM media_tag_by_category WHERE tag_label IS NOT NULL`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var category sql.NullString
		if err := rows.Scan(&name, &category); err != nil {
			return err
		}
		l := n.label(name)
		l.categories = append(l.categories, category.String)
	}
	return rows.Err()
}

// readCompactTags is readTags for a compact library. It reads the assignments
// file by file, the order they are stored in.
func (n *Index) readCompactTags(ctx context.Context, tx *sql.Tx, byNumber map[int64]uint32) error {
	rows, err := tx.QueryContext(ctx, `SELECT id, label, category, EXISTS (SELECT 1 FROM file_tag WHERE tag_id = tag_key.id) FROM tag_key`)
	if err != nil {
		return err
	}
	defer rows.Close()
	type found struct {
		*label
		files []uint32
		last  uint32 // the file last added, plus one
	}
	byLabel, byTag := map[*label]*found{}, map[int64]*found{}
	for rows.Next() {
		var id int64
		var name, category string
		var used bool
		if err := rows.Scan(&id, &name, &category, &used); err != nil {
			return err
		}
		if !used {
			continue
		}
		l := n.label(name)
		l.categories = append(l.categories, category)
		if byLabel[l] == nil {
			byLabel[l] = &found{label: l}
		}
		byTag[id] = byLabel[l]
	}
	if err := rows.Err(); err != nil {
		return err
	}

	rows, err = tx.QueryContext(ctx, `SELECT file_id, tag_id, weight, time_stamp, created_at FROM file_tag ORDER BY file_id, tag_id, time_stamp`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for count := 0; rows.Next(); count++ {
		if count%100_000 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		var file, tagID int64
		var tag Tag
		var created sql.NullInt64
		if err := rows.Scan(&file, &tagID, &tag.Weight, &tag.Time, &created); err != nil {
			return err
		}
		tag.Created = created.Int64
		id, ok := byNumber[file]
		l := byTag[tagID]
		if !ok || l == nil {
			continue // left over from a deleted file, see media.RecountTags
		}
		again := l.last == id+1
		if l.last = id + 1; !again {
			l.files = append(l.files, id)
		}
		l.add(id, n.files[id], tag, again)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, l := range byLabel {
		slices.Sort(l.files)
		l.label.files.AddMany(l.files)
		l.label.files.RunOptimize()
	}
	return nil
}

func (x *Index) label(name string) *label {
	l := x.labels[name]
	if l == nil {
		l = &label{files: roaring.New()}
		x.labels[name] = l
	}
	return l
}

// add records how a file has the tag. again says it already has it at another
// time stamp.
func (l *label) add(id uint32, f *File, tag Tag, again bool) {
	plain := !tag.Weight.Valid && tag.Time == plainTag.Time && f.HasMtime()
	if plain && !again {
		return
	}
	if l.rows == nil {
		l.rows = map[uint32][]Tag{}
	}
	if again && l.rows[id] == nil {
		l.rows[id] = []Tag{plainTag}
	}
	l.rows[id] = append(l.rows[id], tag)
}

// find is the number of a path, in the index now or earlier.
func (x *Index) find(path string) (uint32, bool) {
	if id, ok := x.added[path]; ok {
		return id, true
	}
	i := sort.Search(x.sorted, func(i int) bool { return x.files[i].Path >= path })
	if i < x.sorted && x.files[i].Path == path {
		return uint32(i), true
	}
	return 0, false
}

func (x *Index) apply(ctx context.Context, tx *sql.Tx, changed map[string]bool) error {
	type tagRow struct {
		name, category string
		tag            Tag
	}
	type state struct {
		path string
		file *File // nil without a media row
		tags []tagRow
	}
	readFile, err := tx.PrepareContext(ctx, `SELECT `+fileColumns+` FROM media WHERE path = ?`)
	if err != nil {
		return err
	}
	defer readFile.Close()
	readTags, err := tx.PrepareContext(ctx, `SELECT tag_label, category_label, weight, time_stamp, created_at
		FROM media_tag_by_category WHERE media_path = ? AND tag_label IS NOT NULL ORDER BY tag_label`)
	if err != nil {
		return err
	}
	defer readTags.Close()

	states := make([]state, 0, len(changed))
	recheck := map[string][]string{}
	for path := range changed {
		s := state{path: path}
		s.file, err = scanFile(path, readFile.QueryRowContext(ctx, path).Scan)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		rows, err := readTags.QueryContext(ctx, path)
		if err != nil {
			return err
		}
		for rows.Next() {
			var t tagRow
			var category sql.NullString
			var created sql.NullInt64
			if err := rows.Scan(&t.name, &category, &t.tag.Weight, &t.tag.Time, &created); err != nil {
				rows.Close()
				return err
			}
			t.category, t.tag.Created = category.String, created.Int64
			s.tags = append(s.tags, t)
			// Only refreshes change labels, so reading one without the lock is
			// fine here.
			if l := x.labels[t.name]; l == nil || len(l.categories) != 1 || l.categories[0] != t.category {
				recheck[t.name] = nil
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		states = append(states, s)
	}
	categoriesOf := `SELECT DISTINCT category_label FROM media_tag_by_category WHERE tag_label = ?`
	if x.compact {
		categoriesOf = `SELECT category FROM tag_key WHERE label = ? AND EXISTS (SELECT 1 FROM file_tag WHERE tag_id = tag_key.id)`
	}
	for name := range recheck {
		rows, err := tx.QueryContext(ctx, categoriesOf, name)
		if err != nil {
			return err
		}
		for rows.Next() {
			var category sql.NullString
			if err := rows.Scan(&category); err != nil {
				rows.Close()
				return err
			}
			recheck[name] = append(recheck[name], category.String)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
	}

	x.mu.Lock()
	defer x.mu.Unlock()
	touched := roaring.New()
	for _, s := range states {
		if id, ok := x.find(s.path); ok {
			touched.Add(id)
		}
	}
	for _, l := range x.labels {
		if !l.files.Intersects(touched) {
			continue
		}
		l.files.AndNot(touched)
		if len(l.rows) > 0 {
			for it := touched.Iterator(); it.HasNext(); {
				delete(l.rows, it.Next())
			}
		}
	}
	x.all.AndNot(touched)
	for _, s := range states {
		delete(x.strays, s.path)
		if s.file == nil {
			if len(s.tags) > 0 {
				x.strays[s.path] = true
			}
			continue
		}
		id, ok := x.find(s.path)
		if ok {
			x.files[id] = s.file
		} else {
			id = uint32(len(x.files))
			x.files = append(x.files, s.file)
			x.added[s.path] = id
		}
		x.all.Add(id)
		for _, t := range s.tags {
			l := x.label(t.name)
			l.add(id, s.file, t.tag, !l.files.CheckedAdd(id))
		}
	}
	for name, categories := range recheck {
		x.label(name).categories = categories
	}
	return nil
}

// View answers questions about the index while it can't change.
type View struct{ x *Index }

// Read calls fn with the index as it is now. Sets handed out are copies, and
// Files never change, so both can be used afterwards.
func (x *Index) Read(fn func(v View)) {
	x.mu.RLock()
	defer x.mu.RUnlock()
	fn(View{x})
}

// All is every file.
func (v View) All() *Set { return v.x.all.Clone() }

// File is the file with a number from a Set.
func (v View) File(id uint32) *File { return v.x.files[id] }

// Tagged is the files with any of the labels.
func (v View) Tagged(labels ...string) *Set {
	sets := []*Set{}
	for _, name := range labels {
		if l := v.x.labels[name]; l != nil {
			sets = append(sets, l.files)
		}
	}
	if len(sets) == 1 {
		return sets[0].Clone()
	}
	return roaring.FastOr(sets...)
}

// InCategory is the files with a tag assigned in the category. It is false when
// one of the category's labels is also used in another, which the index doesn't
// tell apart.
func (v View) InCategory(category string) (*Set, bool) {
	sets := []*Set{}
	for _, l := range v.x.labels {
		for _, c := range l.categories {
			if c != category {
				continue
			}
			if len(l.categories) > 1 {
				return nil, false
			}
			sets = append(sets, l.files)
		}
	}
	return roaring.FastOr(sets...), true
}

// Tags is how the file has the label: one entry, or one per time stamp.
func (v View) Tags(name string, id uint32) []Tag {
	if l := v.x.labels[name]; l != nil {
		if rows := l.rows[id]; rows != nil {
			return rows
		}
	}
	return plainTags
}

var plainTags = []Tag{plainTag}

// Paths is the files with these paths.
func (v View) Paths(paths []string) *Set {
	set := roaring.New()
	for _, p := range paths {
		if id, ok := v.x.find(p); ok && v.x.all.Contains(id) {
			set.Add(id)
		}
	}
	return set
}

// Where is the files that match accepts. It is called from several goroutines.
func (v View) Where(match func(f *File) bool) *Set {
	workers := min(runtime.GOMAXPROCS(0), 8)
	parts := make([]*Set, workers)
	var wg sync.WaitGroup
	for w := range parts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			found := []uint32{}
			for i := len(v.x.files) * w / workers; i < len(v.x.files)*(w+1)/workers; i++ {
				if match(v.x.files[i]) {
					found = append(found, uint32(i))
				}
			}
			parts[w] = roaring.BitmapOf(found...)
		}()
	}
	wg.Wait()
	set := roaring.FastOr(parts...)
	set.And(v.x.all) // a removed file keeps its place in the list
	return set
}

// Matcher finds text the way SQLite's LIKE does: ASCII letters in any case.
// With spaced, an underscore is a space, as in the search line.
type Matcher struct {
	text   string
	spaced bool
}

func fold(b byte, spaced bool) byte {
	if b >= 'A' && b <= 'Z' {
		return b + 'a' - 'A'
	}
	if spaced && b == '_' {
		return ' '
	}
	return b
}

func NewMatcher(text string, spaced bool) Matcher {
	b := []byte(text)
	for i := range b {
		b[i] = fold(b[i], spaced)
	}
	return Matcher{string(b), spaced}
}

// In reports whether s contains the text.
func (m Matcher) In(s string) bool {
	n := len(m.text)
	if n == 0 {
		return true
	}
	first := m.text[0]
	for i := 0; i+n <= len(s); i++ {
		if fold(s[i], m.spaced) != first {
			continue
		}
		j := 1
		for j < n && fold(s[i+j], m.spaced) == m.text[j] {
			j++
		}
		if j == n {
			return true
		}
	}
	return false
}

// Name is the part of a path after its last folder.
func Name(path string) string { return path[strings.LastIndexAny(path, `/\`)+1:] }
