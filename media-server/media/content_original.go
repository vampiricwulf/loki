package media

import (
	"database/sql"
	"errors"
)

// Optimized files.
//
// A GIF can be written again smaller with nothing in its picture changed
// (gif_optimizer does that). The bytes it had are gone from the library then,
// and the same GIF downloaded again would be taken for something new.
// content_original remembers what an optimized content was made from:
//
//	size, head, whole              the bytes before, as in the content table
//	now_size, now_head, now_whole  the bytes the library has in their place
//
// It names the content by its bytes and not by its number, so that it can be
// written as soon as the file is, before the file has its number.

// ContentKey is what tells one content from another, see content.go.
type ContentKey struct {
	Size  int64
	Head  string
	Whole string // empty for a file no larger than ContentHeadBytes
}

func ensureContentOriginals(db *sql.DB) error {
	_, err := db.Exec(`CREATE TABLE IF NOT EXISTS content_original (
		size INTEGER NOT NULL,
		head TEXT NOT NULL,
		whole TEXT NOT NULL DEFAULT '',
		now_size INTEGER NOT NULL,
		now_head TEXT NOT NULL,
		now_whole TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (size, head, whole)
	)`)
	return err
}

// RememberOriginal records that the bytes of original were replaced by those
// of now. What was made into original earlier is now, too.
func RememberOriginal(db *sql.DB, original, now ContentKey) error {
	if original == now {
		return nil
	}
	if _, err := db.Exec(`UPDATE content_original SET now_size = ?, now_head = ?, now_whole = ? WHERE now_size = ? AND now_head = ? AND now_whole = ?`,
		now.Size, now.Head, now.Whole, original.Size, original.Head, original.Whole); err != nil {
		return err
	}
	_, err := db.Exec(`INSERT OR REPLACE INTO content_original (size, head, whole, now_size, now_head, now_whole) VALUES (?, ?, ?, ?, ?, ?)`,
		original.Size, original.Head, original.Whole, now.Size, now.Head, now.Whole)
	return err
}

// OptimizedContent gives the content the library has in place of these bytes.
func OptimizedContent(db *sql.DB, original ContentKey) (content int64, now ContentKey, found bool, err error) {
	err = db.QueryRow(`SELECT c.id, c.size, c.head, c.whole FROM content_original o
		JOIN content c ON c.size = o.now_size AND c.head = o.now_head AND c.whole = o.now_whole
		WHERE o.size = ? AND o.head = ? AND o.whole = ?`, original.Size, original.Head, original.Whole).
		Scan(&content, &now.Size, &now.Head, &now.Whole)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, now, false, nil
	}
	return content, now, err == nil, err
}
