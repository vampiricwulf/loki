package media

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/stevecastle/shrike/embedvec"
)

// Converting a library to the compact layout (compact.go).
//
// The converted library is written to a file of its own and compared with the
// old one row by row before the two change places. The old one is only read, and
// is kept beside the new one under BackupSuffix.
//
// The library has to be closed, here and in every other program: something
// saved during the conversion would be missing from the new file, and SQLite
// gives no guarantees for a database that is renamed while it is open
// (https://www.sqlite.org/howtocorrupt.html).

const (
	// BackupSuffix is added to the name of a library that was converted.
	BackupSuffix = ".before-compact"
	// The converted library is written under the first of these and has the
	// second from when it is known to be complete until it takes over.
	unfinishedSuffix = ".compacting"
	finishedSuffix   = ".compact"
)

var (
	ErrAlreadyCompact = errors.New("this library is already compact")
	ErrNotCompact     = errors.New("this library isn't compact")
	ErrLibraryInUse   = errors.New("another program has the library open: close the viewer and anything else that uses it, then try again")
	ErrNewerLibrary   = errors.New("this library was made by a newer version: update this program first")
)

// CheckVersion refuses a library whose layout this version doesn't know.
func CheckVersion(db *sql.DB) error {
	var version int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	if version > CompactVersion {
		return ErrNewerLibrary
	}
	return nil
}

// beforeCheck lets a test damage the converted library.
var beforeCheck func(ctx context.Context, c *sql.Conn) error

// The others let a test do something at those moments.
var beforeSync, beforeSwap, betweenRenames func()

// ConvertLibrary makes the library in the file compact. progress is told each
// step as it starts. After an error, or when ctx ends, the library is as it was.
func ConvertLibrary(ctx context.Context, library string, progress func(step string, number, of int)) error {
	info, err := os.Stat(library)
	if err != nil {
		return err
	}
	if compact, err := fileIsCompact(library); err != nil {
		return err
	} else if compact {
		return ErrAlreadyCompact
	}
	if fileExists(library + BackupSuffix) {
		return fmt.Errorf("%s already exists: move it somewhere else first", library+BackupSuffix)
	}
	if fileExists(library + finishedSuffix) {
		return fmt.Errorf("the compact library you went back from is still there: delete %s or move it somewhere else first", library+finishedSuffix)
	}
	if free, err := FreeSpace(library); err == nil && free < uint64(info.Size()) {
		return fmt.Errorf("not enough free space: converting needs up to %d MB beside the library, and %d MB are free", info.Size()>>20, free>>20)
	}
	return replaceLibrary(ctx, library, BackupSuffix, finishedSuffix, false, progress)
}

// replaceLibrary writes the library anew in the other layout, under the name
// with the suffix replacement, and then puts it in the library's place. The
// library itself is kept under the suffix old. FinishSwitch knows what to do
// when it is interrupted.
func replaceLibrary(ctx context.Context, library, old, replacement string, restore bool, progress func(string, int, int)) error {
	unfinished := library + unfinishedSuffix
	if err := removeDatabase(unfinished); err != nil {
		return err
	}
	compared, err := convertInto(ctx, library, unfinished, restore, progress)
	if err != nil {
		if rmErr := removeDatabase(unfinished); rmErr != nil {
			log.Printf("compact: %v", rmErr)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	if beforeSwap != nil {
		beforeSwap()
	}
	if err := rename(unfinished, library+replacement); err != nil {
		return err
	}
	err = swap(library, library+old, library+replacement, func(old string) error {
		// Nobody can open the old library any more, so this is the last word.
		if now, err := stateOf(old); err != nil {
			return err
		} else if now != compared {
			return fmt.Errorf("the library was changed at the last moment: %w", ErrLibraryInUse)
		}
		if betweenRenames != nil {
			betweenRenames()
		}
		return nil
	})
	// The new one is only worthless while the old one is in its place. A file
	// with the library's name isn't enough: another program can have made it.
	if err != nil && !errors.Is(err, errNotPutBack) {
		_ = os.Remove(library + replacement)
	}
	return err
}

// fileState tells whether a closed library was written to: SQLite counts up a
// number in the first 100 bytes with every change.
type fileState struct {
	size    int64
	changed time.Time
	header  [100]byte
}

func stateOf(file string) (s fileState, err error) {
	f, err := os.Open(file)
	if err != nil {
		return s, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return s, err
	}
	s.size, s.changed = info.Size(), info.ModTime()
	_, err = io.ReadFull(f, s.header[:])
	return s, err
}

func fileIsCompact(library string) (bool, error) {
	db, err := sql.Open("sqlite", fileURI(library)+"?_pragma=busy_timeout=2000")
	if err != nil {
		return false, err
	}
	defer db.Close()
	return IsCompact(db)
}

// GoBack returns to the library as it was before the conversion. The compact one
// is kept under finishedSuffix.
func GoBack(library string) error {
	if !fileExists(library + BackupSuffix) {
		return errors.New("there is no library from before the conversion")
	}
	db, err := sql.Open("sqlite", fileURI(library)+"?_pragma=busy_timeout=2000")
	if err != nil {
		return err
	}
	db.SetMaxOpenConns(1)
	err = leaveWAL(context.Background(), db, "main")
	if closeErr := db.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return swap(library, library+finishedSuffix, library+BackupSuffix, nil)
}

// FinishSwitch cleans up after a conversion that a power cut or crash
// interrupted. Call it before opening a library.
func FinishSwitch(library string) error {
	if err := removeDatabase(library + unfinishedSuffix); err != nil {
		return err
	}
	if fileExists(library) || !fileExists(library+BackupSuffix) {
		return nil
	}
	log.Printf("Finishing a switch of libraries that was interrupted")
	if fileExists(library + finishedSuffix) {
		return rename(library+finishedSuffix, library)
	}
	return rename(library+BackupSuffix, library)
}

// swap renames the library to old and replacement to the library. check, if
// any, looks at the old one in between.
func swap(library, old, replacement string, check func(old string) error) error {
	for _, f := range []string{library, replacement} {
		for _, s := range []string{"-wal", "-shm", "-journal"} {
			if fileExists(f + s) {
				return fmt.Errorf("%s still exists: %w", f+s, ErrLibraryInUse)
			}
		}
	}
	if err := rename(library, old); err != nil {
		return fmt.Errorf("%w (%v)", ErrLibraryInUse, err)
	}
	var err error
	if check != nil {
		err = check(old)
	}
	if err == nil {
		err = rename(replacement, library)
	}
	if err != nil {
		if backErr := rename(old, library); backErr != nil {
			return fmt.Errorf("%w: it is %s now, and the converted one %s. Close all programs that use it, move what has its name (%s) away, and give one of them that name (%v)",
				errNotPutBack, old, replacement, library, errors.Join(err, backErr))
		}
		return err
	}
	return nil
}

var errNotPutBack = errors.New("the library couldn't be put back in its place")

// rename tries for a moment: a virus scanner or backup can hold a new file open.
func rename(from, to string) error {
	for end := time.Now().Add(2 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		err := os.Rename(from, to)
		if err == nil || errors.Is(err, fs.ErrNotExist) || time.Now().After(end) {
			return err
		}
	}
}

// OldLibrary is the file the library last changed places with: the one from
// before the conversion, or the compact one after going back.
func OldLibrary(library string, compact bool) string {
	if compact {
		return library + BackupSuffix
	}
	return library + finishedSuffix
}

// FreeSpace is the number of bytes free on the library's disk.
func FreeSpace(library string) (uint64, error) { return freeSpaceIn(filepath.Dir(library)) }

func fileExists(file string) bool {
	_, err := os.Stat(file)
	return !errors.Is(err, fs.ErrNotExist)
}

func removeDatabase(file string) error {
	for _, s := range []string{"", "-wal", "-shm", "-journal"} {
		if err := os.Remove(file + s); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// fileURI is the file for SQLite, where a # or ? in the name would end it.
func fileURI(file string) string {
	path := (&url.URL{Path: filepath.ToSlash(file)}).EscapedPath()
	if strings.HasPrefix(path, "//") {
		path = "//" + path // a network share; what follows file:// is a host name
	}
	return "file:" + path
}

// leaveWAL works only for the last connection, so it tells whether there are
// others, and it leaves no -wal or -shm file behind.
func leaveWAL(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, schema string) error {
	var mode string
	if err := db.QueryRowContext(ctx, `PRAGMA `+schema+`.journal_mode = DELETE`).Scan(&mode); err != nil {
		if strings.Contains(err.Error(), "locked") || strings.Contains(err.Error(), "SQLITE_BUSY") {
			return ErrLibraryInUse
		}
		return err
	}
	if mode != "delete" {
		return ErrLibraryInUse
	}
	return nil
}

// converter works on one connection: the new library is main, the old one src.
type converter struct {
	*sql.Conn
	ctx context.Context
	// tables are the ones copied as they are.
	tables    []string
	mediaCols []string
	step      func(name string)
	// restore: the old library is the compact one (restore.go).
	restore bool
}

// convertInto also returns the state of the old library that was compared.
func convertInto(ctx context.Context, from, to string, restore bool, progress func(string, int, int)) (compared fileState, err error) {
	db, err := sql.Open("sqlite", fileURI(to)+"?_pragma=busy_timeout=2000&_pragma=journal_mode=OFF&_pragma=synchronous=OFF&_pragma=cache_size=-262144")
	if err != nil {
		return compared, err
	}
	defer db.Close()
	conn, err := db.Conn(ctx)
	if err != nil {
		return compared, err
	}
	defer conn.Close()
	c := &converter{Conn: conn, ctx: ctx, restore: restore}

	if err := c.run(`ATTACH ? AS src`, fileURI(from)); err != nil {
		return compared, err
	}
	if err := c.plan(); err != nil {
		return compared, err
	}
	if err := leaveWAL(ctx, c, "src"); err != nil {
		return compared, err
	}
	// From here to the end nobody can write to the old library, or even open it.
	// Without the exclusive mode that would end at the COMMIT, when the new file
	// still has to be written to the disk.
	if err := c.run(`PRAGMA src.locking_mode = EXCLUSIVE`); err != nil {
		return compared, err
	}
	if err := c.run(`PRAGMA src.cache_size = -262144`); err != nil {
		return compared, err
	}
	if err := c.run(`BEGIN EXCLUSIVE`); err != nil {
		return compared, ErrLibraryInUse
	}

	steps, number := 7+2*len(c.tables), 0
	c.step = func(name string) {
		number++
		progress(name, number, steps)
	}
	damage := func() error {
		if beforeCheck != nil {
			return beforeCheck(ctx, c.Conn)
		}
		return nil
	}
	stages := []func() error{c.convertFilesAndTags, c.copyTables, c.addTriggers, damage, c.checkFiles, c.checkTags, c.checkTables, c.checkFile}
	version := CompactVersion
	if restore {
		stages = []func() error{c.restoreFilesAndTags, c.copyTables, damage, c.checkRestoredFiles, c.checkRestoredTags, c.checkTables, c.checkRestoredFile}
		version = 0
	}
	for _, stage := range stages {
		if err := stage(); err != nil {
			return compared, err
		}
	}

	if err := c.run(fmt.Sprintf(`PRAGMA main.user_version = %d`, version)); err != nil {
		return compared, err
	}
	if err := c.run(`COMMIT`); err != nil {
		return compared, err
	}
	// SQLite was told not to wait for the disk.
	c.step("Writing it to the disk")
	if beforeSync != nil {
		beforeSync()
	}
	if err := syncFile(to); err != nil {
		return compared, err
	}
	if compared, err = stateOf(from); err != nil {
		return compared, err
	}
	if err := conn.Close(); err != nil {
		return compared, err
	}
	return compared, db.Close()
}

func syncFile(file string) error {
	f, err := os.OpenFile(file, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func (c *converter) run(query string, args ...any) error {
	_, err := c.ExecContext(c.ctx, query, args...)
	return err
}

func (c *converter) list(query string, args ...any) (out []string, err error) {
	rows, err := c.QueryContext(c.ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// plan finds out what there is to copy, and stops at anything that would be
// lost.
func (c *converter) plan() error {
	unknown, err := c.list(`SELECT type || ' ' || name FROM src.sqlite_master WHERE (type IN ('trigger', 'view') AND name NOT LIKE 'search\_change\_%' ESCAPE '\') OR sql LIKE 'CREATE VIRTUAL%'`)
	if err != nil {
		return err
	}
	if c.restore {
		// Those a compact library has anyway.
		unknown = slices.DeleteFunc(unknown, func(u string) bool {
			return slices.ContainsFunc(compactSchema, func(s string) bool {
				return strings.HasPrefix(strings.ToLower(s), "create "+u+" ")
			})
		})
	}
	if len(unknown) > 0 {
		return fmt.Errorf("this library has something this version can't convert: %s", strings.Join(unknown, ", "))
	}
	c.tables, err = c.list(`SELECT name FROM src.sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite\_%' ESCAPE '\'
		AND name NOT IN ('media', 'media_tag_by_category', 'search_change'` + c.compactOnly() + `) ORDER BY name`)
	if err != nil {
		return err
	}

	if c.restore {
		for _, t := range []string{"tag_key", "file_tag"} {
			if err := c.checkColumns(t); err != nil {
				return err
			}
		}
	}
	known, err := knownColumns("media")
	if err != nil {
		return err
	}
	if c.mediaCols, err = c.list(`SELECT name FROM pragma_table_info('media', 'src') WHERE name <> 'path' AND NOT (name = 'id' AND ` + c.restoring() + `)`); err != nil {
		return err
	}
	for _, col := range c.mediaCols {
		if col == "id" || !slices.Contains(known, col) {
			return fmt.Errorf("the media table has a column this version doesn't know: %s", col)
		}
	}
	return nil
}

// checkColumns refuses a table with a column that would be lost.
func (c *converter) checkColumns(table string) error {
	known, err := knownColumns(table)
	if err != nil {
		return err
	}
	cols, err := c.list(`SELECT name FROM pragma_table_info(?, 'src')`, table)
	if err != nil {
		return err
	}
	for _, col := range cols {
		if !slices.Contains(known, col) {
			return fmt.Errorf("the table %s has a column this version doesn't know: %s", table, col)
		}
	}
	return nil
}

// knownColumns are those of a table of a compact library.
func knownColumns(table string) ([]string, error) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _, s := range compactSchema {
		if strings.HasPrefix(s, "CREATE TABLE") {
			if _, err := db.Exec(s); err != nil {
				return nil, err
			}
		}
	}
	var cols string
	err = db.QueryRow(`SELECT group_concat(name) FROM pragma_table_info(?)`, table).Scan(&cols)
	return strings.Split(cols, ","), err
}

// usableTags leaves out rows without a file or without a tag, which no search
// or page shows. The + is for SQLite: an index on the tags would be a slow way
// to read them all.
const usableTags = `media_path IS NOT NULL AND +tag_label IS NOT NULL`

func (c *converter) convertFilesAndTags() error {
	for _, s := range compactSchema {
		if strings.HasPrefix(s, "CREATE TABLE") {
			if err := c.run(s); err != nil {
				return err
			}
		}
	}

	c.step("Copying files")
	cols, from := "", ""
	for _, col := range c.mediaCols {
		cols += `, ` + quoteName(col)
		from += `, m.` + quoteName(col)
	}
	// A tag on a path without a row of its own gets one, as it would when added
	// to a compact library. Numbers follow the paths, so that the tags come out
	// in the same order on both sides.
	for _, s := range []string{
		`CREATE TEMP TABLE tags_only (path TEXT PRIMARY KEY) WITHOUT ROWID`,
		// + keeps SQLite to the primary key here, which has all it needs.
		`INSERT INTO tags_only SELECT DISTINCT media_path FROM src.media_tag_by_category t
			WHERE media_path IS NOT NULL AND +tag_label IS NOT NULL AND NOT EXISTS (SELECT 1 FROM src.media WHERE path = t.media_path)`,
		`CREATE TEMP TABLE numbered (id INTEGER PRIMARY KEY, path TEXT)`,
		`INSERT INTO numbered (path) SELECT path FROM src.media WHERE path IS NOT NULL
			UNION ALL SELECT path FROM tags_only ORDER BY 1`,
		`INSERT INTO main.media (id, path` + cols + `) SELECT n.id, n.path` + from + `
			FROM numbered n LEFT JOIN src.media m ON m.path = n.path ORDER BY n.id`,
		`DROP TABLE numbered`,
	} {
		if err := c.run(s); err != nil {
			return err
		}
	}
	var added int
	if err := c.QueryRowContext(c.ctx, `SELECT COUNT(*) FROM tags_only`).Scan(&added); err != nil {
		return err
	}
	if added > 0 {
		log.Printf("compact: added %d file(s) that had tags but weren't in the library", added)
	}
	if err := c.run(`DROP TABLE tags_only`); err != nil {
		return err
	}

	c.step("Copying tags")
	if err := c.run(`INSERT INTO tag_key (label, category)
		SELECT DISTINCT tag_label, COALESCE(category_label, '') FROM src.media_tag_by_category NOT INDEXED WHERE ` + usableTags + ` ORDER BY 1, 2`); err != nil {
		return err
	}
	order, err := c.tagOrder()
	if err != nil {
		return err
	}
	// OR IGNORE: a NULL category or time stamp was different from an empty one,
	// so a file can have a tag twice.
	if err := c.run(`INSERT OR IGNORE INTO file_tag (file_id, tag_id, time_stamp, weight, created_at)
		SELECT (SELECT id FROM media WHERE path = t.media_path),
			(SELECT id FROM tag_key WHERE label = t.tag_label AND category = COALESCE(t.category_label, '')),
			COALESCE(t.time_stamp, 0), t.weight, t.created_at
		FROM src.media_tag_by_category t WHERE ` + usableTags + ` ORDER BY ` + order); err != nil {
		return err
	}

	c.step("Indexing tags")
	for _, s := range compactSchema {
		if strings.HasPrefix(s, "CREATE INDEX") {
			if err := c.run(s); err != nil {
				return err
			}
		}
	}
	return c.run(`UPDATE tag_key SET assignments = (SELECT COUNT(*) FROM file_tag WHERE tag_id = tag_key.id)`)
}

// tagOrder sorts the old tag rows by file, tag, category and time, through the
// primary key unless it has missing values that count as others.
func (c *converter) tagOrder() (string, error) {
	var missing bool
	err := c.QueryRowContext(c.ctx, `SELECT EXISTS (SELECT 1 FROM src.media_tag_by_category WHERE category_label IS NULL OR time_stamp IS NULL)`).Scan(&missing)
	if missing {
		return `media_path, tag_label, COALESCE(category_label, ''), COALESCE(time_stamp, 0)`, err
	}
	return `media_path, tag_label, category_label, time_stamp`, err
}

func (c *converter) copyTables() error {
	for _, t := range c.tables {
		c.step("Copying " + t)
		var create string
		if err := c.QueryRowContext(c.ctx, `SELECT sql FROM src.sqlite_master WHERE type = 'table' AND name = ?`, t).Scan(&create); err != nil {
			return err
		}
		if err := c.run(create); err != nil {
			return fmt.Errorf("%s: %w", t, err)
		}
		if err := c.run(`INSERT INTO main.` + quoteName(t) + ` SELECT * FROM src.` + quoteName(t)); err != nil {
			return fmt.Errorf("%s: %w", t, err)
		}
		if t == "media_embedding" {
			if err := c.recodeVectors(); err != nil {
				return fmt.Errorf("%s: %w", t, err)
			}
		}
	}
	// Numbers already given out aren't given out again.
	if numbered, err := c.list(`SELECT name FROM main.sqlite_master WHERE name = 'sqlite_sequence'`); err != nil {
		return err
	} else if len(numbered) == 0 {
		return c.copyIndexes()
	}
	for _, s := range []string{
		`DELETE FROM main.sqlite_sequence WHERE name <> 'media'`,
		`INSERT INTO main.sqlite_sequence SELECT name, seq FROM src.sqlite_sequence WHERE name IN (SELECT name FROM main.sqlite_master) AND name <> 'media'`,
	} {
		if err := c.run(s); err != nil {
			return err
		}
	}
	return c.copyIndexes()
}

func (c *converter) copyIndexes() error {
	indexes, err := c.list(`SELECT sql FROM src.sqlite_master WHERE type = 'index' AND sql IS NOT NULL AND tbl_name NOT IN ('media_tag_by_category', 'search_change'` + c.compactOnly() + `)
		AND name NOT IN (SELECT name FROM main.sqlite_master WHERE type = 'index')`)
	if err != nil {
		return err
	}
	for _, s := range indexes {
		if err := c.run(s); err != nil {
			return fmt.Errorf("%s: %w", s, err)
		}
	}
	return nil
}

func (c *converter) recodeVectors() error {
	// Emptied and filled again rather than updated, which would leave the old
	// size behind as free space.
	if err := c.run(`DELETE FROM main.media_embedding`); err != nil {
		return err
	}
	cols, err := c.list(`SELECT name FROM pragma_table_info('media_embedding', 'src')`)
	if err != nil {
		return err
	}
	dim, vector := slices.Index(cols, "dim"), slices.Index(cols, "vector")
	if dim < 0 || vector < 0 {
		return errors.New("unexpected columns")
	}
	insert, err := c.PrepareContext(c.ctx, `INSERT INTO main.media_embedding VALUES (?`+strings.Repeat(", ?", len(cols)-1)+`)`)
	if err != nil {
		return err
	}
	defer insert.Close()
	return c.each(`SELECT * FROM src.media_embedding ORDER BY rowid`, func(row []any) error {
		row[vector] = c.vector(row[dim], row[vector])
		_, err := insert.ExecContext(c.ctx, row...)
		return err
	})
}

// vector is a stored vector the way the new library stores it.
func (c *converter) vector(dim, vector any) any {
	if c.restore {
		return doubled(dim, vector)
	}
	return halved(dim, vector)
}

// halved is a stored vector at half precision, or as it is when it doesn't have
// the length it should.
func halved(dim, vector any) any {
	n, _ := dim.(int64)
	b, ok := vector.([]byte)
	if !ok || n <= 0 || int64(len(b)) != 4*n {
		return vector
	}
	v, err := embedvec.Decode(b)
	if err != nil {
		return vector
	}
	return embedvec.EncodeHalf(v)
}

func (c *converter) addTriggers() error {
	for _, s := range compactSchema {
		if strings.HasPrefix(s, "CREATE TRIGGER") || strings.HasPrefix(s, "CREATE VIEW") {
			if err := c.run(s); err != nil {
				return err
			}
		}
	}
	return nil
}

// cursor reads a query row by row.
type cursor struct {
	rows *sql.Rows
	row  []any
	ptrs []any
}

func (c *converter) open(query string) (*cursor, error) {
	rows, err := c.QueryContext(c.ctx, query)
	if err != nil {
		return nil, err
	}
	cols, err := rows.Columns()
	if err != nil {
		rows.Close()
		return nil, err
	}
	r := &cursor{rows: rows, row: make([]any, len(cols)), ptrs: make([]any, len(cols))}
	for i := range r.row {
		r.ptrs[i] = &r.row[i]
	}
	return r, nil
}

// next reads a row into r.row. It is false after the last one.
func (r *cursor) next() (bool, error) {
	if !r.rows.Next() {
		return false, r.rows.Err()
	}
	return true, r.rows.Scan(r.ptrs...)
}

func (c *converter) each(query string, fn func(row []any) error) error {
	r, err := c.open(query)
	if err != nil {
		return err
	}
	defer r.rows.Close()
	for {
		if ok, err := r.next(); !ok || err != nil {
			return err
		}
		if err := fn(r.row); err != nil {
			return err
		}
	}
}

func sameValue(a, b any) bool {
	switch x := a.(type) {
	case []byte:
		y, ok := b.([]byte)
		return ok && bytes.Equal(x, y)
	case time.Time:
		y, ok := b.(time.Time)
		return ok && x.Equal(y)
	case int64:
		if y, ok := b.(float64); ok {
			return float64(x) == y
		}
	case float64:
		if y, ok := b.(int64); ok {
			return x == float64(y)
		}
	}
	return a == b
}

func quoteName(name string) string { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }

func shown(v any) string {
	s := fmt.Sprint(v)
	if len(s) > 60 {
		s = s[:60] + "..."
	}
	return s
}

// The checks go through both libraries side by side. They read the new one
// the way it was written, so none of the rows can hide behind another.

func (c *converter) checkFiles() error {
	c.step("Checking files")
	cols := `path`
	for _, col := range c.mediaCols {
		cols += `, ` + quoteName(col)
	}
	old, err := c.open(`SELECT ` + cols + ` FROM src.media WHERE path IS NOT NULL ORDER BY path`)
	if err != nil {
		return err
	}
	defer old.rows.Close()
	now, err := c.open(`SELECT ` + cols + ` FROM main.media ORDER BY id`)
	if err != nil {
		return err
	}
	defer now.rows.Close()
	for {
		if ok, err := old.next(); !ok || err != nil {
			return err
		}
		for {
			ok, err := now.next()
			if err != nil {
				return err
			}
			if !ok {
				return fmt.Errorf("media: %v is missing", old.row[0])
			}
			if sameValue(now.row[0], old.row[0]) {
				break
			}
			// A path that only had tags. Anything else is in the wrong place.
			for _, v := range now.row[1:] {
				if v != nil {
					return fmt.Errorf("media: %v is missing or out of order", old.row[0])
				}
			}
		}
		for i, v := range old.row {
			if !sameValue(v, now.row[i]) {
				return fmt.Errorf("media: %v: %s is %s instead of %s", old.row[0], append([]string{"path"}, c.mediaCols...)[i], shown(now.row[i]), shown(v))
			}
		}
	}
}

func (c *converter) checkTags() error {
	c.step("Checking tags")
	order, err := c.tagOrder()
	if err != nil {
		return err
	}
	old, err := c.open(`SELECT media_path, tag_label, COALESCE(category_label, ''), COALESCE(time_stamp, 0), weight, created_at
		FROM src.media_tag_by_category WHERE ` + usableTags + ` ORDER BY ` + order)
	if err != nil {
		return err
	}
	defer old.rows.Close()
	now, err := c.open(`SELECT m.path, k.label, k.category, t.time_stamp, t.weight, t.created_at
		FROM main.file_tag t CROSS JOIN main.media m ON m.id = t.file_id CROSS JOIN main.tag_key k ON k.id = t.tag_id
		ORDER BY t.file_id, t.tag_id, t.time_stamp`)
	if err != nil {
		return err
	}
	defer now.rows.Close()

	sameTag := func(a, b []any) bool {
		return sameValue(a[0], b[0]) && sameValue(a[1], b[1]) && sameValue(a[2], b[2]) && sameValue(a[3], b[3])
	}
	more, err := old.next()
	if err != nil {
		return err
	}
	repeated := 0
	for more {
		ok, err := now.next()
		if err != nil {
			return err
		}
		if !ok || !sameTag(old.row, now.row) {
			return fmt.Errorf("media_tag_by_category: %v: the tag %v is missing or wrong", old.row[0], old.row[1])
		}
		// Rows that count as the same tag become one, with the details of one.
		first := slices.Clone(old.row)
		matches := false
		for more && sameTag(first, old.row) {
			matches = matches || sameValue(old.row[4], now.row[4]) && sameValue(old.row[5], now.row[5])
			repeated++
			if more, err = old.next(); err != nil {
				return err
			}
		}
		repeated--
		if !matches {
			return fmt.Errorf("media_tag_by_category: %v, %v: weight %s and created_at %s instead of %s and %s",
				first[0], first[1], shown(now.row[4]), shown(now.row[5]), shown(first[4]), shown(first[5]))
		}
	}
	if ok, err := now.next(); ok || err != nil {
		return errors.Join(err, errors.New("media_tag_by_category: there are more tags than before"))
	}

	var without int
	if err := c.QueryRowContext(c.ctx, `SELECT (SELECT COUNT(*) FROM src.media_tag_by_category WHERE NOT (`+usableTags+`)) + (SELECT COUNT(*) FROM src.media WHERE path IS NULL)`).Scan(&without); err != nil {
		return err
	}
	if repeated+without > 0 {
		log.Printf("compact: left out %d tag row(s) that repeat another and %d row(s) without a file or tag", repeated, without)
	}

	wrong, err := c.list(`SELECT label FROM tag_key WHERE assignments <> (SELECT COUNT(*) FROM file_tag WHERE tag_id = tag_key.id) LIMIT 1`)
	if err != nil {
		return err
	}
	if len(wrong) > 0 {
		return fmt.Errorf("tag_key: the count of %s is wrong", wrong[0])
	}
	return nil
}

func (c *converter) checkTables() error {
	for _, t := range c.tables {
		c.step("Checking " + t)
		if err := c.checkTable(t); err != nil {
			return err
		}
	}
	return nil
}

func (c *converter) checkTable(t string) error {
	order := ` ORDER BY rowid`
	if err := c.run(`SELECT rowid FROM src.` + quoteName(t) + ` LIMIT 0`); err != nil {
		order = `` // WITHOUT ROWID: in the order of the primary key
	}
	cols, err := c.list(`SELECT name FROM pragma_table_info(?, 'src')`, t)
	if err != nil {
		return err
	}
	old, err := c.open(`SELECT * FROM src.` + quoteName(t) + order)
	if err != nil {
		return err
	}
	defer old.rows.Close()
	now, err := c.open(`SELECT * FROM main.` + quoteName(t) + order)
	if err != nil {
		return err
	}
	defer now.rows.Close()
	dim, vector := -1, -1
	if t == "media_embedding" {
		dim, vector = slices.Index(cols, "dim"), slices.Index(cols, "vector")
	}
	for n := 1; ; n++ {
		a, err := old.next()
		if err != nil {
			return err
		}
		b, err := now.next()
		if err != nil {
			return err
		}
		if a != b {
			return fmt.Errorf("%s: the number of rows differs", t)
		}
		if !a {
			return nil
		}
		for i, v := range old.row {
			if i == vector {
				v = c.vector(old.row[dim], v)
			}
			if !sameValue(v, now.row[i]) {
				return fmt.Errorf("%s: row %d: %s differs", t, n, cols[i])
			}
		}
	}
}

func (c *converter) checkFile() error {
	c.step("Checking the file")
	if err := c.checkIntegrity(append([]string{"media", "tag_key"}, c.tables...)); err != nil {
		return err
	}
	// SQLite would look up every tag of every file on its own, which takes
	// minutes. Two sums over all of them take seconds.
	var sums [2]string
	for i, from := range []string{"INDEXED BY sqlite_autoindex_file_tag_1", "INDEXED BY by_tag"} {
		if err := c.QueryRowContext(c.ctx, `SELECT COUNT(*) || ' ' || COALESCE(SUM((file_id * 1000003 + tag_id * 7919) % 2147483647), 0)
			|| ' ' || COALESCE(SUM((file_id * 31 + 7) * (tag_id + 1) % 998244353), 0) FROM main.file_tag `+from).Scan(&sums[i]); err != nil {
			return err
		}
	}
	if sums[0] != sums[1] {
		return errors.New("the index by_tag doesn't match its table")
	}

	return c.checkReferences()
}

func (c *converter) checkIntegrity(tables []string) error {
	// The quick check leaves out whether the indexes match their tables.
	checks := []string{`PRAGMA main.quick_check`}
	for _, t := range tables {
		checks = append(checks, `PRAGMA main.integrity_check(`+quoteName(t)+`)`)
	}
	for _, check := range checks {
		problems, err := c.list(check)
		if err != nil {
			return err
		}
		if len(problems) != 1 || problems[0] != "ok" {
			return fmt.Errorf("%s: %s", check, strings.Join(problems, "; "))
		}
	}
	return nil
}

func (c *converter) checkReferences() error {
	// The old library can have references to tags or categories that are gone.
	// Those are copied with the rest.
	var now, old int
	for schema, n := range map[string]*int{"main": &now, "src": &old} {
		if err := c.each(`PRAGMA `+schema+`.foreign_key_check`, func([]any) error { *n++; return nil }); err != nil {
			return err
		}
	}
	if now > old {
		return fmt.Errorf("foreign key check: %d problems, where the old library has %d", now, old)
	}
	return nil
}
