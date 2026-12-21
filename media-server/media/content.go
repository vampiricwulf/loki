package media

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
)

// Content numbers.
//
// The library knows a file by its path, so two copies of one picture are two
// entries with nothing in common, and an entry can't tell that its file was
// changed or moved. A content row stands for one distinct file content, and
// each entry points at the content its file had when it was last looked at:
//
//	content.size   bytes
//	content.head   SHA-256 of the first ContentHeadBytes, as media.hash
//	content.whole  SHA-256 of the whole file, for a file over ContentHeadBytes
//
// Two files are the same content when size and head are equal and, over
// ContentHeadBytes, whole is equal too.
//
// A build before this one read a large file to the end only once another
// file had the same size and head, and left whole empty until then. Of the
// contents with one size and head at most one is like that. Such a content
// covers how its files start, and a file written again with another end
// could not be told from them. It gets its whole when one of its files is
// looked at again, which reads every file of it (tasks/identify.go).
//
// media.seen_size, seen_mtime and seen_file are the file's size, modified
// time (ms) and id on its drive at that look. An entry whose file still has
// them is not read again. seen_mtime is not media.mtime: the names of a
// hard-linked file share a date on disk and keep their own in the library.
//
// Nothing here is a trigger: the converter refuses a library with one it
// doesn't know, and the desktop app deletes entries on its own. SweepContent
// removes the rows that are left over.

// ContentHeadBytes is how much of a file its head covers.
const ContentHeadBytes = 3 * 1024 * 1024

var contentColumns = []string{"content_id INTEGER", "seen_size INTEGER", "seen_mtime INTEGER", "seen_file TEXT"}

// EnsureContentSchema adds the content table and the media columns. The
// media table must exist.
func EnsureContentSchema(db *sql.DB) error {
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS content (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		size INTEGER NOT NULL,
		head TEXT NOT NULL,
		whole TEXT NOT NULL DEFAULT '',
		UNIQUE (size, head, whole)
	)`); err != nil {
		return fmt.Errorf("content schema: %w", err)
	}
	if err := ensureContentOriginals(db); err != nil {
		return fmt.Errorf("content schema: %w", err)
	}
	have := map[string]bool{}
	rows, err := db.Query(`SELECT name FROM pragma_table_info('media')`)
	if err != nil {
		return fmt.Errorf("content schema: %w", err)
	}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return err
		}
		have[name] = true
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, col := range contentColumns {
		if have[strings.Fields(col)[0]] {
			continue
		}
		if _, err := db.Exec(`ALTER TABLE media ADD COLUMN ` + col); err != nil {
			return fmt.Errorf("content schema: %w", err)
		}
	}
	for _, stmt := range []string{
		`CREATE INDEX IF NOT EXISTS idx_media_content ON media(content_id) WHERE content_id IS NOT NULL`,
		`CREATE INDEX IF NOT EXISTS idx_media_seen_file ON media(seen_file) WHERE seen_file IS NOT NULL`,
		// The entries still to be identified, by what the Hash step stored for
		// them. It empties as they get their numbers.
		`CREATE INDEX IF NOT EXISTS idx_media_no_content ON media(hash, "size") WHERE content_id IS NULL AND hash IS NOT NULL`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			return fmt.Errorf("content schema: %w", err)
		}
	}
	return nil
}

// HasContentColumns tells whether this library has content numbers. A table
// a test or an older build made has not, and is used as before.
func HasContentColumns(db *sql.DB) bool {
	var n int
	err := db.QueryRow(`SELECT (SELECT COUNT(*) FROM pragma_table_info('media') WHERE name IN ('content_id', 'seen_size', 'seen_mtime', 'seen_file'))
		+ (SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'content')`).Scan(&n)
	return err == nil && n == len(contentColumns)+1
}

// SweepContent removes the content rows no entry points at, and tells how
// many there were. What such a content was made from goes with it.
func SweepContent(db *sql.DB) (int64, error) {
	res, err := db.Exec(`DELETE FROM content WHERE NOT EXISTS (SELECT 1 FROM media WHERE media.content_id = content.id)`)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return n, err
	}
	_, err = db.Exec(`DELETE FROM content_original WHERE NOT EXISTS (SELECT 1 FROM content c
		WHERE c.size = now_size AND c.head = now_head AND c.whole = now_whole)`)
	return n, err
}

// PathGone tells whether a local file is missing while its drive or storage
// root can be reached, which is what Cleanup checks before it forgets an
// entry. Cleanup's other guard, a root where most files are missing, takes a
// scan of the whole root and isn't applied here.
func PathGone(path string) bool {
	if strings.Contains(path, "://") {
		return false
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		return false
	}
	return cleanupRootAvailable(cleanupRoot(path))
}

// IsBareEntry tells whether an entry holds nothing a person or a model put
// there: what Ingest has just added.
func IsBareEntry(db *sql.DB, path string) (bool, error) {
	var bare bool
	err := db.QueryRow(`SELECT COALESCE(m.description, '') = '' AND COALESCE(m.transcript, '') = ''
		AND COALESCE(m.views, 0) = 0 AND COALESCE(m.battles, 0) = 0
		AND NOT EXISTS (SELECT 1 FROM media_tag_by_category t WHERE t.media_path = m.path)
		AND NOT EXISTS (SELECT 1 FROM face f WHERE f.media_path = m.path)
		FROM media m WHERE m.path = ?`, path).Scan(&bare)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return bare, err
}
