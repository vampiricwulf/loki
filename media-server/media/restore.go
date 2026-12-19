package media

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"slices"
	"strings"

	"github.com/stevecastle/shrike/embedvec"
)

// Turning a compact library into one with the original tables again, for
// programs that only know those. It goes the way of the conversion (convert.go):
// a new file, compared with the library before it takes over.
//
// Going back (GoBack) is something else: it returns to the file from before the
// conversion, without anything that was changed since.

// RestoreLibrary gives the compact library in the file the original layout. The
// compact one is kept, as it is after going back. After an error, or when ctx
// ends, the library is as it was.
func RestoreLibrary(ctx context.Context, library string, progress func(step string, number, of int)) error {
	if _, err := os.Stat(library); err != nil {
		return err
	}
	if err := checkRestorable(library); err != nil {
		return err
	}
	// Until the switch the new library has the name of the one from before the
	// conversion. That makes this last step the same as going back, and
	// interrupting it as harmless.
	if fileExists(library + BackupSuffix) {
		return fmt.Errorf("another copy of the library is still there: delete %s or move it somewhere else first", library+BackupSuffix)
	}
	if fileExists(library + finishedSuffix) {
		return fmt.Errorf("%s already exists: move it somewhere else first", library+finishedSuffix)
	}
	return replaceLibrary(ctx, library, finishedSuffix, BackupSuffix, true, progress)
}

// checkRestorable refuses what isn't a compact library this version knows, and
// one that the disk has no room for.
func checkRestorable(library string) error {
	db, err := sql.Open("sqlite", fileURI(library)+"?_pragma=busy_timeout=2000")
	if err != nil {
		return err
	}
	defer db.Close()
	if err := CheckVersion(db); err != nil {
		return err
	}
	if compact, err := IsCompact(db); err != nil {
		return err
	} else if !compact {
		return ErrNotCompact
	}
	needed, err := OriginalSize(db)
	if err != nil {
		return err
	}
	if free, err := FreeSpace(library); err == nil && free < uint64(needed) {
		return fmt.Errorf("not enough free space: this needs up to %d MB beside the library, and %d MB are free", needed>>20, free>>20)
	}
	return nil
}

// OriginalSize estimates the bytes a compact library would take with the
// original tables, rather too many than too few.
func OriginalSize(db *sql.DB) (size int64, err error) {
	// Each tag of a file takes a row in the table and an entry in its primary
	// key and three more indexes. Of those five, three hold the path, four the
	// tag and four the category.
	err = db.QueryRow(`SELECT CAST(
			(SELECT page_count FROM pragma_page_count) * (SELECT page_size FROM pragma_page_size)
			+ (SELECT COALESCE(SUM(assignments * (4 * LENGTH(CAST(label AS BLOB)) + 4 * LENGTH(CAST(category AS BLOB)) + 80
				+ 3 * (SELECT COALESCE(AVG(LENGTH(CAST(path AS BLOB))), 0) FROM media))), 0) FROM tag_key) * 11 / 10
			+ (SELECT COALESCE(SUM(dim), 0) * 4 FROM media_embedding) AS INTEGER)`).Scan(&size)
	return size, err
}

// compactOnly are the tables behind the view, as more names for a list.
func (c *converter) compactOnly() string {
	if c.restore {
		return `, 'tag_key', 'file_tag'`
	}
	return ``
}

// restoring is a condition for SQL.
func (c *converter) restoring() string {
	if c.restore {
		return `1`
	}
	return `0`
}

// startupTagIndexes are the ones the server adds when it opens a library
// (ensureIndexes). Made here, that doesn't take minutes then.
var startupTagIndexes = []string{
	`CREATE INDEX idx_mtbc_category_label ON media_tag_by_category(category_label)`,
	`CREATE INDEX idx_mtbc_tag_category ON media_tag_by_category(tag_label, category_label)`,
}

// originalSchema is what InitializeSchema and the search indexes make of the
// two tables that a compact library has in another form.
func originalSchema() (tables, indexes []string, err error) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return nil, nil, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if err := InitializeSchema(db); err != nil {
		return nil, nil, err
	}
	if err := EnsureSearchIndexes(context.Background(), db, func(string, ...any) {}); err != nil {
		return nil, nil, err
	}
	rows, err := db.Query(`SELECT type, sql FROM sqlite_master WHERE tbl_name IN ('media', 'media_tag_by_category') AND sql IS NOT NULL ORDER BY name`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, s string
		if err := rows.Scan(&kind, &s); err != nil {
			return nil, nil, err
		}
		if kind == "table" {
			tables = append(tables, s)
		} else {
			indexes = append(indexes, s)
		}
	}
	return tables, append(indexes, startupTagIndexes...), rows.Err()
}

// compactTags reads the tags by path, so that the original table and its
// primary key are filled in order. The order of the joins is the one that needs
// no sorting.
const compactTags = ` FROM src.media m CROSS JOIN src.file_tag t ON t.file_id = m.id CROSS JOIN src.tag_key k ON k.id = t.tag_id
	ORDER BY m.path, t.tag_id, t.time_stamp`

func (c *converter) restoreFilesAndTags() error {
	tables, indexes, err := originalSchema()
	if err != nil {
		return err
	}
	for _, s := range tables {
		if err := c.run(s); err != nil {
			return err
		}
	}

	c.step("Copying files")
	cols := `path`
	for _, col := range c.mediaCols {
		cols += `, ` + quoteName(col)
	}
	if err := c.run(`INSERT INTO main.media (` + cols + `) SELECT ` + cols + ` FROM src.media ORDER BY id`); err != nil {
		return err
	}

	c.step("Copying tags")
	if err := c.run(`INSERT INTO main.media_tag_by_category (media_path, tag_label, category_label, weight, time_stamp, created_at)
		SELECT m.path, k.label, k.category, t.weight, t.time_stamp, t.created_at` + compactTags); err != nil {
		return err
	}

	c.step("Indexing tags")
	for _, s := range indexes {
		if err := c.run(s); err != nil {
			return err
		}
	}
	return nil
}

// doubled is a stored vector as 32-bit numbers, which is all that other
// versions know, or as it is when it doesn't have half that length.
func doubled(dim, vector any) any {
	n, _ := dim.(int64)
	b, ok := vector.([]byte)
	if !ok || n <= 0 || int64(len(b)) != 2*n {
		return vector
	}
	v, err := embedvec.DecodeDim(b, int(n))
	if err != nil {
		return vector
	}
	return embedvec.Encode(v)
}

// compareRows goes through two queries side by side.
func (c *converter) compareRows(what, oldQuery, newQuery string) error {
	old, err := c.open(oldQuery)
	if err != nil {
		return err
	}
	defer old.rows.Close()
	now, err := c.open(newQuery)
	if err != nil {
		return err
	}
	defer now.rows.Close()
	cols, err := now.rows.Columns()
	if err != nil {
		return err
	}
	for {
		a, err := old.next()
		if err != nil {
			return err
		}
		b, err := now.next()
		if err != nil {
			return err
		}
		if a != b {
			return fmt.Errorf("%s: the number of rows differs", what)
		}
		if !a {
			return nil
		}
		for i, v := range old.row {
			if !sameValue(v, now.row[i]) {
				return fmt.Errorf("%s: %v: %s is %s instead of %s", what, old.row[0], cols[i], shown(now.row[i]), shown(v))
			}
		}
	}
}

func (c *converter) checkRestoredFiles() error {
	c.step("Checking files")
	cols := `path`
	for _, col := range c.mediaCols {
		cols += `, ` + quoteName(col)
	}
	return c.compareRows("media", `SELECT `+cols+` FROM src.media ORDER BY id`, `SELECT `+cols+` FROM main.media ORDER BY rowid`)
}

func (c *converter) checkRestoredTags() error {
	c.step("Checking tags")
	const cols = `media_path, tag_label, category_label, weight, time_stamp, created_at`
	if err := c.compareRows("media_tag_by_category", `SELECT m.path, k.label, k.category, t.weight, t.time_stamp, t.created_at`+compactTags,
		`SELECT `+cols+` FROM main.media_tag_by_category ORDER BY rowid`); err != nil {
		return err
	}
	// Both sides come from the same joins, so this counts without them.
	var old, now int
	if err := c.QueryRowContext(c.ctx, `SELECT (SELECT COUNT(*) FROM src.file_tag), (SELECT COUNT(*) FROM main.media_tag_by_category)`).Scan(&old, &now); err != nil {
		return err
	}
	if old == now {
		return nil
	}
	var leftover int
	if err := c.QueryRowContext(c.ctx, `SELECT COUNT(*) FROM src.file_tag WHERE file_id NOT IN (SELECT id FROM src.media) OR tag_id NOT IN (SELECT id FROM src.tag_key)`).Scan(&leftover); err != nil {
		return err
	}
	if old-leftover != now {
		return fmt.Errorf("media_tag_by_category: %d tags instead of %d", now, old-leftover)
	}
	log.Printf("compact: left out %d tag(s) of files that are gone", leftover)
	return nil
}

func (c *converter) checkRestoredFile() error {
	c.step("Checking the file")
	_, indexes, err := originalSchema()
	if err != nil {
		return err
	}
	have, err := c.list(`SELECT sql FROM main.sqlite_master WHERE type = 'index' AND sql IS NOT NULL`)
	if err != nil {
		return err
	}
	for _, s := range indexes {
		if !slices.Contains(have, s) {
			return errors.New("missing: " + strings.TrimSpace(s))
		}
	}
	if err := c.checkIntegrity(append([]string{"media", "media_tag_by_category"}, c.tables...)); err != nil {
		return err
	}
	return c.checkReferences()
}
