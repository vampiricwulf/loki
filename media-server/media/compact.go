package media

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"fmt"
	"regexp"
)

// A compact library holds the same things as any other in a fraction of the
// space. The path of a file and the label of a tag are stored once, and an
// assignment is a pair of numbers instead of repeating both, in the table and
// again in each of its indexes.
//
// Everything that isn't a library search goes on using media_tag_by_category,
// which is then a view with triggers. What a view can't do: no ON CONFLICT
// clause, no rowid, and RowsAffected is always 0.

// CompactVersion is the user_version of a compact library. Any other library
// has 0.
const CompactVersion = 1

var compactSchema = []string{
	// The short columns come first: SQLite reads a row from the start, and a
	// description or transcript can run over several pages.
	//
	// AUTOINCREMENT, so that a file never gets the number of a deleted one.
	`CREATE TABLE media (
		"path" TEXT NOT NULL UNIQUE,
		elo REAL,
		height INTEGER,
		width INTEGER,
		mtime INTEGER,
		battles INTEGER,
		"size" INTEGER,
		hash TEXT,
		views INTEGER,
		wins INTEGER,
		losses INTEGER,
		thumbnail_path_600 TEXT,
		thumbnail_path_1200 TEXT,
		description TEXT,
		transcript TEXT,
		preview BLOB,
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		content_id INTEGER,
		seen_size INTEGER,
		seen_mtime INTEGER,
		seen_file TEXT
	)`,
	// assignments is the number of file_tag rows, so that listing the tags with
	// their counts doesn't read those.
	`CREATE TABLE tag_key (
		id INTEGER PRIMARY KEY,
		label TEXT NOT NULL,
		category TEXT NOT NULL,
		assignments INTEGER NOT NULL DEFAULT 0,
		UNIQUE (label, category)
	)`,
	`CREATE TABLE file_tag (
		file_id INTEGER NOT NULL REFERENCES media (id) ON DELETE CASCADE,
		tag_id INTEGER NOT NULL,
		time_stamp REAL NOT NULL DEFAULT 0,
		weight REAL,
		created_at INTEGER,
		PRIMARY KEY (file_id, tag_id, time_stamp)
	) WITHOUT ROWID`,
	// All of a row, so that a search for a tag reads nothing else.
	`CREATE INDEX by_tag ON file_tag (tag_id, file_id, weight, time_stamp, created_at)`,

	`CREATE TRIGGER file_tag_insert AFTER INSERT ON file_tag BEGIN
		UPDATE tag_key SET assignments = assignments + 1 WHERE id = NEW.tag_id;
	END`,
	`CREATE TRIGGER file_tag_delete AFTER DELETE ON file_tag BEGIN
		UPDATE tag_key SET assignments = assignments - 1 WHERE id = OLD.tag_id;
	END`,
	`CREATE TRIGGER file_tag_update AFTER UPDATE OF tag_id ON file_tag WHEN NEW.tag_id <> OLD.tag_id BEGIN
		UPDATE tag_key SET assignments = assignments - 1 WHERE id = OLD.tag_id;
		UPDATE tag_key SET assignments = assignments + 1 WHERE id = NEW.tag_id;
	END`,
	// The viewer works without foreign keys, so the cascade isn't enough.
	`CREATE TRIGGER media_delete_tags AFTER DELETE ON media BEGIN
		DELETE FROM file_tag WHERE file_id = OLD.id;
	END`,

	`CREATE VIEW media_tag_by_category AS
		SELECT m.path AS media_path, k.label AS tag_label, k.category AS category_label, t.weight, t.time_stamp, t.created_at
		FROM file_tag t JOIN media m ON m.id = t.file_id JOIN tag_key k ON k.id = t.tag_id`,

	// The viewer can tag a file that isn't in the library. The old table took
	// the path alone; here the file needs its number, so it is added.
	`CREATE TRIGGER tag_view_insert INSTEAD OF INSERT ON media_tag_by_category
	WHEN NEW.media_path IS NOT NULL AND NEW.tag_label IS NOT NULL BEGIN
		INSERT INTO media (path) SELECT NEW.media_path
			WHERE NOT EXISTS (SELECT 1 FROM media WHERE path = NEW.media_path);
		INSERT INTO tag_key (label, category) SELECT NEW.tag_label, COALESCE(NEW.category_label, '')
			WHERE NOT EXISTS (SELECT 1 FROM tag_key WHERE label = NEW.tag_label AND category = COALESCE(NEW.category_label, ''));
		INSERT INTO file_tag (file_id, tag_id, time_stamp, weight, created_at) VALUES (
			(SELECT id FROM media WHERE path = NEW.media_path),
			(SELECT id FROM tag_key WHERE label = NEW.tag_label AND category = COALESCE(NEW.category_label, '')),
			COALESCE(NEW.time_stamp, 0), NEW.weight, NEW.created_at);
	END`,
	`CREATE TRIGGER tag_view_delete INSTEAD OF DELETE ON media_tag_by_category BEGIN
		DELETE FROM file_tag
		WHERE file_id = (SELECT id FROM media WHERE path = OLD.media_path)
			AND tag_id = (SELECT id FROM tag_key WHERE label = OLD.tag_label AND category = OLD.category_label)
			AND time_stamp = OLD.time_stamp;
	END`,
	// Tags given a path that isn't in the library belong to a file that was
	// renamed. Renaming it moves all of them, and from the second one on the old
	// path is gone and the new one is the file.
	`CREATE TRIGGER tag_view_update INSTEAD OF UPDATE ON media_tag_by_category
	WHEN NEW.media_path IS NOT NULL AND NEW.tag_label IS NOT NULL BEGIN
		UPDATE media SET path = NEW.media_path
			WHERE path = OLD.media_path AND NEW.media_path <> OLD.media_path
			AND NOT EXISTS (SELECT 1 FROM media WHERE path = NEW.media_path);
		INSERT INTO tag_key (label, category) SELECT NEW.tag_label, COALESCE(NEW.category_label, '')
			WHERE NOT EXISTS (SELECT 1 FROM tag_key WHERE label = NEW.tag_label AND category = COALESCE(NEW.category_label, ''));
		UPDATE file_tag SET
			file_id = (SELECT id FROM media WHERE path = NEW.media_path),
			tag_id = (SELECT id FROM tag_key WHERE label = NEW.tag_label AND category = COALESCE(NEW.category_label, '')),
			time_stamp = COALESCE(NEW.time_stamp, 0), weight = NEW.weight, created_at = NEW.created_at
		WHERE file_id = COALESCE((SELECT id FROM media WHERE path = OLD.media_path), (SELECT id FROM media WHERE path = NEW.media_path))
			AND tag_id = (SELECT id FROM tag_key WHERE label = OLD.tag_label AND category = OLD.category_label)
			AND time_stamp = OLD.time_stamp;
	END`,
}

// CreateCompactSchema makes an empty database a compact library. The tables it
// doesn't change come from InitializeSchema, as always.
func CreateCompactSchema(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, s := range compactSchema {
		if _, err := tx.ExecContext(ctx, s); err != nil {
			return fmt.Errorf("creating the compact tables: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf(`PRAGMA user_version = %d`, CompactVersion)); err != nil {
		return err
	}
	return tx.Commit()
}

// IsCompact reports whether the library has the compact layout.
func IsCompact(db *sql.DB) (bool, error) { return isCompact(context.Background(), db) }

func isCompact(ctx context.Context, db interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}) (bool, error) {
	var version int
	err := db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version)
	return version >= CompactVersion, err
}

// RecountTags removes the tags of files that are gone and corrects the number
// of assignments of each tag, and returns how many were wrong. Triggers keep
// both right, except that SQLite doesn't run them for a row that a statement
// with OR REPLACE removes.
func RecountTags(ctx context.Context, db *sql.DB) (fixed int, err error) {
	// Nearly always nothing is wrong. Finding that out only reads, so nobody
	// waits for it.
	const wrong = `WITH n AS MATERIALIZED (SELECT tag_id, COUNT(*) AS n FROM file_tag GROUP BY tag_id)
		SELECT k.id, COALESCE(n.n, 0) AS n FROM tag_key k LEFT JOIN n ON n.tag_id = k.id WHERE k.assignments <> COALESCE(n.n, 0)`
	// This goes from file to file. Looking up the file of every tag takes many
	// times as long.
	const orphans = `WITH RECURSIVE f(id) AS (
			SELECT MIN(file_id) FROM file_tag
			UNION ALL
			SELECT (SELECT MIN(file_id) FROM file_tag WHERE file_id > f.id) FROM f WHERE f.id IS NOT NULL
		) SELECT id FROM f WHERE id IS NOT NULL AND id NOT IN (SELECT id FROM media)`
	var ok bool
	if err := db.QueryRowContext(ctx, `SELECT NOT EXISTS (`+orphans+`) AND NOT EXISTS (`+wrong+`)`).Scan(&ok); err != nil || ok {
		return 0, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM file_tag WHERE file_id IN (`+orphans+`)`); err != nil {
		return 0, err
	}
	res, err := tx.ExecContext(ctx, `UPDATE tag_key SET assignments = w.n FROM (`+wrong+`) AS w WHERE w.id = tag_key.id`)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	return int(n), tx.Commit()
}

// compactRewrites turn a search written for the tag table into one on the
// numbers behind the view, which is up to several times as fast. The searches
// are put together from a few fixed phrases, and values are always bound
// parameters, so there is nothing else in them to match. The viewer reads the
// same file (src/main/compact.ts).
//
//go:embed compact-sql.json
var compactRewritesJSON []byte

var spaces = regexp.MustCompile(`\s+`)

var compactRewrites = func() (out []struct {
	from *regexp.Regexp
	to   string
}) {
	var pairs [][2]string
	if err := json.Unmarshal(compactRewritesJSON, &pairs); err != nil {
		panic("compact-sql.json: " + err.Error())
	}
	for _, p := range pairs {
		out = append(out, struct {
			from *regexp.Regexp
			to   string
		}{regexp.MustCompile(p[0]), p[1]})
	}
	return out
}()

// SearchSQL is the query as the library's layout wants it.
func SearchSQL(db interface {
	QueryRow(query string, args ...any) *sql.Row
}, query string) string {
	var version int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil || version < CompactVersion {
		return query // the view answers it as well
	}
	query = spaces.ReplaceAllString(query, " ")
	for _, r := range compactRewrites {
		query = r.from.ReplaceAllString(query, r.to)
	}
	return query
}
