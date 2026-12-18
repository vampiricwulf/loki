package media

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"time"
)

// searchIndexes hold every column a library search reads, so a search never
// visits the rows. On a large library that is the difference between reading
// one run of the file and one random read per matching file: tens of seconds
// for a first search. src/main/search-indexes.ts creates the same ones.
var searchIndexes = []struct{ name, sql string }{
	{"idx_media_list", `CREATE INDEX IF NOT EXISTS idx_media_list ON media(path, elo, height, width, mtime, battles)`},
	{"idx_mtbc_tag_files", `CREATE INDEX IF NOT EXISTS idx_mtbc_tag_files ON media_tag_by_category(tag_label, media_path, weight, time_stamp, created_at)`},
}

// startupIndexTagLimit is the most tag assignments a library can have for its
// search indexes to be built without asking: a couple of seconds' work, short
// enough for a waiting writer to sit out.
const startupIndexTagLimit = 1_000_000

// startupIndexMediaLimit is the same for files. Fewer, as their rows hold
// descriptions and transcripts that building the index has to read past.
const startupIndexMediaLimit = 200_000

// EnsureSearchIndexes creates the search indexes that are missing, telling say
// what it does. On a library with millions of tags this takes a minute or more,
// and nothing else can write to the database meanwhile, so such a library gets
// it from a job the user starts.
func EnsureSearchIndexes(ctx context.Context, db *sql.DB, say func(format string, args ...any)) error {
	for _, ix := range searchIndexes {
		have, err := hasIndex(ctx, db, ix.name)
		if err != nil {
			return err
		}
		if have {
			continue
		}
		start := time.Now()
		if _, err := db.ExecContext(ctx, ix.sql); err != nil {
			return fmt.Errorf("building %s: %w", ix.name, err)
		}
		say("Built the search index %s in %s", ix.name, time.Since(start).Round(100*time.Millisecond))
	}
	return nil
}

func hasIndex(ctx context.Context, db *sql.DB, name string) (bool, error) {
	var n int
	err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = ?`, name).Scan(&n)
	return n > 0, err
}

// EnsureSearchIndexesAtStartup builds a small library's search indexes. A big
// one only gets a log line naming the job: searches work without the indexes,
// and locking the database for a minute is not start-up's decision to make.
func EnsureSearchIndexesAtStartup(db *sql.DB) error {
	ctx := context.Background()
	// The highest rowid stands in for a count, which would read the table.
	var tags, files sql.NullInt64
	if err := db.QueryRow(`SELECT (SELECT MAX(rowid) FROM media_tag_by_category), (SELECT MAX(rowid) FROM media)`).Scan(&tags, &files); err != nil {
		return err
	}
	if tags.Int64 <= startupIndexTagLimit && files.Int64 <= startupIndexMediaLimit {
		return EnsureSearchIndexes(ctx, db, log.Printf)
	}
	for _, ix := range searchIndexes {
		have, err := hasIndex(ctx, db, ix.name)
		if err != nil {
			return err
		}
		if !have {
			log.Printf("This library has no search indexes yet: run the \"Speed Up Searches\" job once for much faster searches")
			return nil
		}
	}
	return nil
}
