package media_test

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stevecastle/shrike/embedvec"
	"github.com/stevecastle/shrike/media"
)

func restore(t testing.TB, file string) error {
	t.Helper()
	return media.RestoreLibrary(context.Background(), file, func(string, int, int) {})
}

// compactLibrary is a library that was made compact and used after that.
func compactLibrary(t testing.TB, more ...string) string {
	t.Helper()
	file := filledLibrary(t)
	if err := convert(t, file); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(file + media.BackupSuffix); err != nil {
		t.Fatal(err)
	}
	db := openFile(t, file)
	if err := media.InitializeSchema(db); err != nil {
		t.Fatal(err)
	}
	exec(t, db,
		`INSERT INTO media (path, elo, description) VALUES ('/0 new.jpg', 1200, 'Added later'), ('/untagged.jpg', NULL, NULL)`,
		`INSERT INTO media_tag_by_category VALUES ('/0 new.jpg', 'cat', 'General', 2, 0, 5), ('/0 new.jpg', 'zebra', 'Other', NULL, 3.5, 6), ('/a.jpg', 'zebra', 'Other', NULL, 0, 7)`,
		`DELETE FROM media_tag_by_category WHERE media_path = '/b.jpg' AND tag_label = 'dog'`,
		`UPDATE media SET path = '/renamed.jpg' WHERE path = '/b.jpg'`,
		`INSERT INTO battle (winner_path, loser_path) VALUES ('/0 new.jpg', '/a.jpg')`)
	if err := media.UpsertEmbedding(db, "/0 new.jpg", "m", embedvec.Normalize([]float32{4, 3, 2, 1}), 1); err != nil {
		t.Fatal(err)
	}
	exec(t, db, more...)
	db.Close()
	return file
}

const everyFile = `SELECT path, description, transcript, elo, views, wins, losses, size, hash, width, height, battles, mtime, preview, thumbnail_path_600 FROM media ORDER BY path`
const everyTag = `SELECT media_path, tag_label, category_label, weight, time_stamp, created_at FROM media_tag_by_category ORDER BY 1, 2, 3, 5`

func TestRestoreKeepsEverything(t *testing.T) {
	file := compactLibrary(t)
	db := openFile(t, file)
	const others = `SELECT winner_path || loser_path FROM battle UNION ALL SELECT name FROM person UNION ALL SELECT stdout FROM jobs UNION ALL SELECT label || COALESCE(category_label, '-') FROM tag`
	files, tags, rest := rowsOf(t, db, everyFile), rowsOf(t, db, everyTag), rowsOf(t, db, others)
	later, _, _ := media.GetEmbedding(db, "/0 new.jpg", "m")
	db.Close()

	if err := restore(t, file); err != nil {
		t.Fatal(err)
	}
	for _, left := range []string{"-wal", "-shm", ".compacting", media.BackupSuffix} {
		if exists(file + left) {
			t.Errorf("%s was left behind", left)
		}
	}
	if !exists(file + ".compact") {
		t.Error("the compact library wasn't kept")
	}

	db = openFile(t, file)
	for query, want := range map[string]string{everyFile: files, everyTag: tags, others: rest, `PRAGMA user_version`: "0\n", `PRAGMA integrity_check`: "ok\n"} {
		if got := rowsOf(t, db, query); got != want {
			t.Errorf("%s\n%s\nwant\n%s", query, got, want)
		}
	}
	// An older version reads fingerprints without knowing of the half ones.
	var b []byte
	if err := db.QueryRow(`SELECT vector FROM media_embedding WHERE media_path = '/0 new.jpg'`).Scan(&b); err != nil {
		t.Fatal(err)
	}
	if v, err := embedvec.Decode(b); err != nil || len(v) != 4 || embedvec.Cosine(v, later) < 0.999 {
		t.Errorf("fingerprint %v %v, was %v", v, err, later)
	}
	exec(t, db, `INSERT INTO person (name) VALUES ('New')`)
	if got := rowsOf(t, db, `SELECT id FROM person WHERE name = 'New'`); got != "10\n" {
		t.Errorf("new person gets number %s", got)
	}

	// Its tables are those of a library that never was compact.
	fresh := openFile(t, filepath.Join(t.TempDir(), "fresh.db"))
	if err := media.InitializeSchema(fresh); err != nil {
		t.Fatal(err)
	}
	if err := media.EnsureSearchIndexesAtStartup(fresh); err != nil {
		t.Fatal(err)
	}
	exec(t, fresh, media.StartupTagIndexes()...)
	const schema = `SELECT type, name, sql FROM sqlite_master WHERE name <> 'jobs' AND tbl_name <> 'jobs' ORDER BY type, name`
	if got, want := rowsOf(t, db, schema), rowsOf(t, fresh, schema); got != want {
		t.Errorf("tables\n%s\nwant\n%s", got, want)
	}

	if err := restore(t, file); !errors.Is(err, media.ErrNotCompact) {
		t.Errorf("once more: %v", err)
	}
}

// There and back again, as often as one likes.
func TestRestoreAndConvertAgain(t *testing.T) {
	file := compactLibrary(t)
	db := openFile(t, file)
	files, tags := rowsOf(t, db, everyFile), rowsOf(t, db, everyTag)
	db.Close()
	if err := restore(t, file); err != nil {
		t.Fatal(err)
	}
	if err := convert(t, file); err == nil {
		t.Error("converted over the compact library that was kept")
	}
	if err := os.Remove(file + ".compact"); err != nil {
		t.Fatal(err)
	}
	if err := convert(t, file); err != nil {
		t.Fatal(err)
	}
	db = openFile(t, file)
	if f, g := rowsOf(t, db, everyFile), rowsOf(t, db, everyTag); f != files || g != tags {
		t.Errorf("files\n%s\nwant\n%s\ntags\n%s\nwant\n%s", f, files, g, tags)
	}
}

func TestRestoreLeavesTheLibraryAlone(t *testing.T) {
	refused := func(t *testing.T, file string, run func() error) error {
		t.Helper()
		before, _ := os.ReadFile(file)
		err := run()
		if err == nil {
			t.Fatal("no error")
		}
		after, _ := os.ReadFile(file)
		if len(before) != len(after) || string(before[100:]) != string(after[100:]) {
			t.Error("the library changed")
		}
		for _, s := range []string{".compact", ".compacting"} {
			if exists(file + s) {
				t.Errorf("%s was left behind", s)
			}
		}
		return err
	}
	t.Run("in use", func(t *testing.T) {
		file := compactLibrary(t)
		rowsOf(t, openFile(t, file), everyFile)
		if err := refused(t, file, func() error { return restore(t, file) }); !errors.Is(err, media.ErrLibraryInUse) || exists(file+media.BackupSuffix) {
			t.Error(err)
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		file := compactLibrary(t)
		ctx, cancel := context.WithCancel(context.Background())
		err := refused(t, file, func() error {
			return media.RestoreLibrary(ctx, file, func(step string, i, n int) {
				if i == n/2 {
					cancel()
				}
			})
		})
		if !errors.Is(err, context.Canceled) || exists(file+media.BackupSuffix) {
			t.Error(err)
		}
	})
	t.Run("old library still there", func(t *testing.T) {
		file := compactLibrary(t)
		if err := os.WriteFile(file+media.BackupSuffix, []byte("precious"), 0o644); err != nil {
			t.Fatal(err)
		}
		refused(t, file, func() error { return restore(t, file) })
		if b, _ := os.ReadFile(file + media.BackupSuffix); string(b) != "precious" {
			t.Error("the old library was touched")
		}
	})
	t.Run("unknown column", func(t *testing.T) {
		file := compactLibrary(t, `ALTER TABLE media ADD COLUMN colour TEXT`)
		if err := refused(t, file, func() error { return restore(t, file) }); !strings.Contains(err.Error(), "colour") {
			t.Error(err)
		}
	})
	t.Run("unknown tag column", func(t *testing.T) {
		file := compactLibrary(t, `ALTER TABLE file_tag ADD COLUMN colour TEXT`)
		if err := refused(t, file, func() error { return restore(t, file) }); !strings.Contains(err.Error(), "colour") {
			t.Error(err)
		}
	})
	t.Run("newer layout", func(t *testing.T) {
		file := compactLibrary(t, `PRAGMA user_version = 2`)
		if err := refused(t, file, func() error { return restore(t, file) }); !errors.Is(err, media.ErrNewerLibrary) {
			t.Error(err)
		}
	})
	t.Run("unknown trigger", func(t *testing.T) {
		file := compactLibrary(t, `CREATE TRIGGER mine AFTER INSERT ON media BEGIN SELECT 1; END`)
		if err := refused(t, file, func() error { return restore(t, file) }); !strings.Contains(err.Error(), "mine") {
			t.Error(err)
		}
	})
	t.Run("saved at the last moment", func(t *testing.T) {
		file := compactLibrary(t)
		media.SetBeforeSwap(t, func() {
			db := openFile(t, file)
			exec(t, db, `INSERT INTO media (path) VALUES ('/late.jpg')`)
			db.Close()
		})
		if err := restore(t, file); !errors.Is(err, media.ErrLibraryInUse) || exists(file+media.BackupSuffix) || exists(file+".compact") {
			t.Error(err)
		}
		if got := rowsOf(t, openFile(t, file), `SELECT path FROM media WHERE path = '/late.jpg'`); got == "" {
			t.Error("it is lost")
		}
	})
}

func TestRestoreChecksTheResult(t *testing.T) {
	for damage, what := range map[string]string{
		`DELETE FROM media_tag_by_category WHERE time_stamp > 3`:                                                                   "media_tag_by_category",
		`UPDATE media_tag_by_category SET weight = 3 WHERE weight = 1.5`:                                                           "media_tag_by_category",
		`INSERT INTO media_tag_by_category VALUES ('/a.jpg', 'extra', 'x', NULL, 0, 1)`:                                            "media_tag_by_category",
		`DELETE FROM media WHERE path = '/untagged.jpg'`:                                                                           "media",
		`INSERT INTO media (path) VALUES ('/extra.jpg')`:                                                                           "media",
		`UPDATE media SET elo = 1 WHERE elo = 1200`:                                                                                "elo",
		`UPDATE person SET name = 'x'`:                                                                                             "person",
		`UPDATE media_embedding SET vector = zeroblob(16)`:                                                                         "media_embedding",
		`PRAGMA writable_schema = ON; DELETE FROM sqlite_master WHERE name = 'idx_mtbc_tag_files'; PRAGMA writable_schema = RESET`: "",
	} {
		t.Run(damage, func(t *testing.T) {
			file := compactLibrary(t)
			media.SetConvertDamage(t, damage)
			if err := restore(t, file); err == nil || !strings.Contains(err.Error(), what) {
				t.Errorf("%v", err)
			}
			if exists(file+media.BackupSuffix) || exists(file+".compact") {
				t.Error("files left behind")
			}
		})
	}
}

// A tag that no file can be found for is in no search. It must not stop the way
// back, and a tag that is only lost on the way must.
func TestRestoreWithLeftovers(t *testing.T) {
	file := compactLibrary(t, `INSERT INTO file_tag (file_id, tag_id) VALUES (999, 1)`)
	db := openFile(t, file)
	tags := rowsOf(t, db, everyTag)
	db.Close()
	if err := restore(t, file); err != nil {
		t.Fatal(err)
	}
	if got := rowsOf(t, openFile(t, file), everyTag); got != tags {
		t.Errorf("%s\nwant\n%s", got, tags)
	}
}

// The switch can be interrupted between the two renames.
func TestRestoreInterrupted(t *testing.T) {
	file := compactLibrary(t)
	db := openFile(t, file)
	files := rowsOf(t, db, everyFile)
	db.Close()
	if err := restore(t, file); err != nil {
		t.Fatal(err)
	}
	// As it is after the first of them.
	if err := os.Rename(file, file+media.BackupSuffix); err != nil {
		t.Fatal(err)
	}
	if err := media.FinishSwitch(file); err != nil {
		t.Fatal(err)
	}
	db = openFile(t, file)
	if got := rowsOf(t, db, everyFile); got != files {
		t.Errorf("%s\nwant\n%s", got, files)
	}
	if compact, _ := media.IsCompact(db); !compact || !exists(file+media.BackupSuffix) {
		t.Error("not the library that was in use")
	}
}

func TestRestoreCountsItsSteps(t *testing.T) {
	file := compactLibrary(t)
	last, total := 0, 0
	if err := media.RestoreLibrary(context.Background(), file, func(_ string, i, n int) {
		if i != last+1 {
			t.Errorf("step %d after %d", i, last)
		}
		last, total = i, n
	}); err != nil {
		t.Fatal(err)
	}
	if last != total || total == 0 {
		t.Errorf("ended at %d of %d", last, total)
	}
}

// The estimate may not be too low, or the disk could run full.
func TestOriginalSize(t *testing.T) {
	file := filledLibrary(t, `INSERT INTO media (path) WITH n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 3000) SELECT '/a folder with a long name/picture ' || i || '.jpg' FROM n`,
		`INSERT INTO media_tag_by_category SELECT m.path, 'tag ' || n.i, 'Suggested', 1, 0, 1 FROM media m, (WITH n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 20) SELECT i FROM n) n WHERE m.path LIKE '/a folder%'`)
	if err := convert(t, file); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(file + media.BackupSuffix)
	db, err := sql.Open("sqlite", "file:"+strings.ReplaceAll(file, "#", "%23"))
	if err != nil {
		t.Fatal(err)
	}
	estimate, err := media.OriginalSize(db)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err := restore(t, file); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(file)
	if estimate < info.Size() || estimate > info.Size()*3/2 {
		t.Errorf("estimated %d, it takes %d", estimate, info.Size())
	}
}

// Content numbers go with the library both ways.
func TestContentNumbersSurviveRestoreAndConvert(t *testing.T) {
	t.Run("a new library", func(t *testing.T) { contentNumbersSurvive(t, false) })
	// A library from before content numbers has the columns added at the end
	// of its media table, not where a new one has them.
	t.Run("an older library", func(t *testing.T) { contentNumbersSurvive(t, true) })
}

func contentNumbersSurvive(t *testing.T, older bool) {
	file := compactLibrary(t)
	db := openFile(t, file)
	if older {
		for _, stmt := range []string{`DROP INDEX idx_media_content`, `DROP INDEX idx_media_seen_file`, `DROP INDEX idx_media_no_content`,
			`ALTER TABLE media DROP COLUMN content_id`, `ALTER TABLE media DROP COLUMN seen_size`, `ALTER TABLE media DROP COLUMN seen_mtime`, `ALTER TABLE media DROP COLUMN seen_file`} {
			exec(t, db, stmt)
		}
		if err := media.EnsureContentSchema(db); err != nil {
			t.Fatal(err)
		}
		if last := rowsOf(t, db, `SELECT name FROM pragma_table_info('media') ORDER BY cid DESC LIMIT 1`); !strings.Contains(last, "seen_file") {
			t.Fatalf("the columns are not at the end: last is %s", last)
		}
	}
	exec(t, db, `INSERT INTO content (size, head, whole) VALUES (5, 'h', ''), (9000000, 'g', 'w')`)
	exec(t, db, `UPDATE media SET content_id = 2, seen_size = 9000000, seen_mtime = 7, seen_file = 'a:b' WHERE id = (SELECT MIN(id) FROM media)`)
	const numbers = `SELECT m.path, m.content_id, m.seen_size, m.seen_mtime, m.seen_file, c.size, c.head, c.whole FROM media m JOIN content c ON c.id = m.content_id
		UNION ALL SELECT 'contents', COUNT(*), 0, 0, '', 0, '', '' FROM content`
	want := rowsOf(t, db, numbers)
	db.Close()
	if !strings.Contains(want, "9000000") {
		t.Fatalf("nothing to compare: %s", want)
	}
	if err := restore(t, file); err != nil {
		t.Fatal(err)
	}
	db = openFile(t, file)
	if got := rowsOf(t, db, numbers); got != want {
		t.Errorf("after restoring\n%s\nwant\n%s", got, want)
	}
	db.Close()
	if err := os.Remove(file + ".compact"); err != nil {
		t.Fatal(err)
	}
	if err := convert(t, file); err != nil {
		t.Fatal(err)
	}
	db = openFile(t, file)
	if got := rowsOf(t, db, numbers); got != want {
		t.Errorf("after converting again\n%s\nwant\n%s", got, want)
	}
}
