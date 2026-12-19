package media_test

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stevecastle/shrike/embedvec"
	"github.com/stevecastle/shrike/media"
	_ "modernc.org/sqlite"
)

func openFile(t testing.TB, file string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+strings.ReplaceAll(file, "#", "%23")+"?_pragma=busy_timeout=100&_pragma=journal_mode=WAL")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func exec(t testing.TB, db *sql.DB, statements ...string) {
	t.Helper()
	for _, s := range statements {
		if _, err := db.Exec(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
}

// filledLibrary is a closed library with something in many of its tables, and
// in the tag table what years of use leave behind.
func filledLibrary(t testing.TB, more ...string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "my library #1.db")
	db := openFile(t, file)
	if err := media.InitializeSchema(db); err != nil {
		t.Fatal(err)
	}
	exec(t, db,
		`INSERT INTO category (label, weight) VALUES ('General', 1), ('Other', 2)`,
		`INSERT INTO tag (label, category_label) VALUES ('cat', 'General'), ('dog', 'General'), ('lost', 'No such category')`,
		`INSERT INTO media (path, description, transcript, elo, views, wins, losses, size, hash, width, height, battles, mtime, preview, thumbnail_path_600) VALUES
			('/b.jpg', 'A cat', 'meow', 1500.5, 1, 2, 3, 4, 'abc', 640, 480, 5, 1700000000000, x'0102', '/t.jpg'), ('/a.jpg', NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL), (NULL, 'x', NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL)`,
		`INSERT INTO media_tag_by_category VALUES
			('/b.jpg', 'cat', 'General', 1.5, 0, 1700000000), ('/b.jpg', 'cat', 'General', NULL, 12.25, NULL), ('/b.jpg', 'dog', 'General', NULL, 0, 1700000000000),
			('/a.jpg', 'cat', 'Other', NULL, NULL, 1), ('/a.jpg', 'dog', NULL, NULL, 0, 1), ('/gone.jpg', 'dog', 'General', NULL, 0, 1),
			(NULL, 'dog', 'General', NULL, 0, 1), ('/a.jpg', NULL, 'General', NULL, 0, 1)`,
		`INSERT INTO battle (winner_path, loser_path) VALUES ('/a.jpg', '/b.jpg')`,
		`INSERT INTO person (id, name) VALUES (7, 'Someone'), (9, 'Nobody')`,
		`DELETE FROM person WHERE id = 9`,
		`CREATE TABLE jobs (id TEXT PRIMARY KEY, stdout TEXT)`, `INSERT INTO jobs VALUES ('j', '["line"]')`,
	)
	if err := media.UpsertEmbedding(db, "/b.jpg", "m", embedvec.Normalize([]float32{1, -2, 3, 0.1}), 1); err != nil {
		t.Fatal(err)
	}
	exec(t, db, more...)
	db.Close()
	return file
}

func convert(t testing.TB, file string) error {
	t.Helper()
	return media.ConvertLibrary(context.Background(), file, func(string, int, int) {})
}

func exists(file string) bool { _, err := os.Stat(file); return err == nil }

func rowsOf(t testing.TB, db *sql.DB, query string) string {
	t.Helper()
	rows, err := db.Query(query)
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	var b strings.Builder
	for rows.Next() {
		vals, ptrs := make([]any, len(cols)), make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintln(&b, vals...)
	}
	return b.String()
}

func TestConvertKeepsEverything(t *testing.T) {
	file := filledLibrary(t)
	const cols = `path, description, transcript, elo, views, wins, losses, size, hash, width, height, battles, mtime, preview, thumbnail_path_600`
	before := openFile(t, file)
	mediaRows := rowsOf(t, before, `SELECT `+cols+` FROM media WHERE path IS NOT NULL ORDER BY path`)
	before.Close()

	if err := convert(t, file); err != nil {
		t.Fatal(err)
	}
	for _, left := range []string{"-wal", "-shm", ".compact", ".compacting", media.BackupSuffix + "-wal", media.BackupSuffix + "-shm"} {
		if exists(file + left) {
			t.Errorf("%s was left behind", left)
		}
	}
	db := openFile(t, file)
	if compact, _ := media.IsCompact(db); !compact {
		t.Fatal("the library isn't compact")
	}
	if got := rowsOf(t, db, `SELECT `+cols+` FROM media WHERE path <> '/gone.jpg' ORDER BY path`); got != mediaRows {
		t.Errorf("files\n%s\nwant\n%s", got, mediaRows)
	}
	want := strings.Join([]string{
		`/a.jpg cat Other <nil> 0 1`, `/a.jpg dog  <nil> 0 1`,
		`/b.jpg cat General 1.5 0 1700000000`, `/b.jpg cat General <nil> 12.25 <nil>`, `/b.jpg dog General <nil> 0 1700000000000`,
		`/gone.jpg dog General <nil> 0 1`, ``}, "\n")
	if got := rowsOf(t, db, `SELECT * FROM media_tag_by_category ORDER BY 1, 2, 3, 5`); got != want {
		t.Errorf("tags\n%s\nwant\n%s", got, want)
	}
	if got := rowsOf(t, db, `SELECT label, category, assignments FROM tag_key ORDER BY 1, 2`); got != "cat General 2\ncat Other 1\ndog  1\ndog General 2\n" {
		t.Errorf("counts\n%s", got)
	}
	if got := rowsOf(t, db, `SELECT winner_path FROM battle UNION ALL SELECT name FROM person UNION ALL SELECT stdout FROM jobs`); got != "/a.jpg\nSomeone\n[\"line\"]\n" {
		t.Errorf("other tables: %s", got)
	}
	if v, ok, err := media.GetEmbedding(db, "/b.jpg", "m"); err != nil || !ok || embedvec.Cosine(v, embedvec.Normalize([]float32{1, -2, 3, 0.1})) < 0.999 {
		t.Errorf("fingerprint %v %v %v", v, ok, err)
	}
	// The number of a deleted person isn't used again.
	exec(t, db, `INSERT INTO person (name) VALUES ('New')`)
	if got := rowsOf(t, db, `SELECT id FROM person WHERE name = 'New'`); got != "10\n" {
		t.Errorf("new person gets number %s", got)
	}
	// And the server can open it as any other.
	if err := media.InitializeSchema(db); err != nil {
		t.Error(err)
	}
	exec(t, db, `INSERT INTO media_tag_by_category VALUES ('/a.jpg', 'new', 'Other', NULL, 0, 1)`)
	if err := convert(t, file); !errors.Is(err, media.ErrAlreadyCompact) {
		t.Errorf("converting again: %v", err)
	}
}

// Nothing may touch the library when the conversion doesn't go through.
func TestConvertLeavesTheLibraryAlone(t *testing.T) {
	unchanged := func(t *testing.T, file string, run func() error) error {
		t.Helper()
		before, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		runErr := run()
		if runErr == nil {
			t.Fatal("no error")
		}
		after, err := os.ReadFile(file)
		// Leaving WAL mode changes the header and nothing else.
		if err != nil || len(before) != len(after) || !bytes.Equal(before[100:], after[100:]) {
			t.Errorf("the library changed: %v", err)
		}
		for _, s := range []string{media.BackupSuffix, ".compact", ".compacting"} {
			if exists(file + s) {
				t.Errorf("%s was left behind", s)
			}
		}
		return runErr
	}
	t.Run("in use", func(t *testing.T) {
		file := filledLibrary(t)
		viewer := openFile(t, file)
		rowsOf(t, viewer, `SELECT path FROM media`)
		if err := unchanged(t, file, func() error { return convert(t, file) }); !errors.Is(err, media.ErrLibraryInUse) {
			t.Error(err)
		}
		exec(t, viewer, `INSERT INTO media (path) VALUES ('/new.jpg')`)
	})
	t.Run("cancelled", func(t *testing.T) {
		file := filledLibrary(t)
		ctx, cancel := context.WithCancel(context.Background())
		err := unchanged(t, file, func() error {
			return media.ConvertLibrary(ctx, file, func(step string, i, n int) {
				if i == n/2 {
					cancel()
				}
			})
		})
		if !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	})
	t.Run("unknown column", func(t *testing.T) {
		file := filledLibrary(t, `ALTER TABLE media ADD COLUMN colour TEXT`)
		if err := unchanged(t, file, func() error { return convert(t, file) }); !strings.Contains(err.Error(), "colour") {
			t.Error(err)
		}
	})
	t.Run("unknown trigger", func(t *testing.T) {
		file := filledLibrary(t, `CREATE TRIGGER mine AFTER INSERT ON media BEGIN SELECT 1; END`)
		if err := unchanged(t, file, func() error { return convert(t, file) }); !strings.Contains(err.Error(), "mine") {
			t.Error(err)
		}
	})
}

func TestConvertChecksTheResult(t *testing.T) {
	for what, damage := range map[string]string{
		"/b.jpg":          `DELETE FROM file_tag WHERE time_stamp > 0`,
		"weight":          `UPDATE file_tag SET weight = 3 WHERE weight = 1.5`,
		"/a.jpg":          `DELETE FROM media WHERE path = '/a.jpg'`,
		"media":           `UPDATE media SET elo = 1 WHERE elo > 1`,
		"person":          `UPDATE person SET name = 'x'`,
		"jobs":            `DELETE FROM jobs`,
		"media_embedding": `UPDATE media_embedding SET vector = zeroblob(8)`,
		"count":           `UPDATE tag_key SET assignments = 7 WHERE label = 'dog'`,
		// As many entries as there are tags, leading to other files.
		"by_tag": `DROP INDEX by_tag; CREATE INDEX by_tag ON file_tag (tag_id, (file_id + 1), weight, time_stamp, created_at);
			PRAGMA writable_schema = ON; UPDATE sqlite_master SET sql = 'CREATE INDEX by_tag ON file_tag (tag_id, file_id, weight, time_stamp, created_at)' WHERE name = 'by_tag';
			PRAGMA writable_schema = RESET`,
	} {
		t.Run(what, func(t *testing.T) {
			file := filledLibrary(t)
			media.SetConvertDamage(t, damage)
			if err := convert(t, file); err == nil || !strings.Contains(err.Error(), what) {
				t.Errorf("%s: %v", damage, err)
			}
			if exists(file + media.BackupSuffix) {
				t.Error("it switched all the same")
			}
		})
	}
}

func TestGoBackAndFinishSwitch(t *testing.T) {
	file := filledLibrary(t)
	if err := media.GoBack(file); err == nil {
		t.Error("went back to nothing")
	}
	if err := convert(t, file); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(file + media.BackupSuffix)
	if err != nil {
		t.Fatal(err)
	}
	inUse := openFile(t, file)
	exec(t, inUse, `INSERT INTO media (path) VALUES ('/later.jpg')`)
	if err := media.GoBack(file); !errors.Is(err, media.ErrLibraryInUse) {
		t.Errorf("went back under an open library: %v", err)
	}
	inUse.Close()

	// Power cut between the two renames, when it is converted and when it goes back.
	if err := os.Rename(file, file+".compact"); err != nil {
		t.Fatal(err)
	}
	if err := media.FinishSwitch(file); err != nil || !exists(file) || exists(file+".compact") {
		t.Fatalf("not finished: %v", err)
	}

	if err := media.GoBack(file); err != nil {
		t.Fatal(err)
	}
	if now, _ := os.ReadFile(file); !bytes.Equal(now, original) {
		t.Error("not the old library")
	}
	// What was changed in the meantime is still there, beside it.
	if !exists(file+".compact") || exists(file+media.BackupSuffix) {
		t.Error("the compact library is gone")
	}
	// A start without anything to finish doesn't touch either.
	if err := os.WriteFile(file+".compacting", []byte("half"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := media.FinishSwitch(file); err != nil || !exists(file+".compact") || exists(file+".compacting") {
		t.Errorf("%v", err)
	}
	if err := os.Remove(file + ".compact"); err != nil {
		t.Fatal(err)
	}
	if err := convert(t, file); err != nil {
		t.Errorf("converting once more: %v", err)
	}
}

func TestNewerLibraryIsRefused(t *testing.T) {
	file := filledLibrary(t, fmt.Sprintf(`PRAGMA user_version = %d`, media.CompactVersion+1))
	if err := media.CheckVersion(openFile(t, file)); !errors.Is(err, media.ErrNewerLibrary) {
		t.Error(err)
	}
	if err := media.CheckVersion(openFile(t, filledLibrary(t))); err != nil {
		t.Error(err)
	}
}

// Another program opens the library after it was compared, saves something and
// closes it again.
func TestConvertNoticesALateSave(t *testing.T) {
	file := filledLibrary(t)
	media.SetBeforeSwap(t, func() {
		db := openFile(t, file)
		exec(t, db, `INSERT INTO media_tag_by_category (media_path, tag_label, category_label, time_stamp) VALUES ('/a.jpg', 'late', 'General', 0)`)
		db.Close()
	})
	if err := convert(t, file); !errors.Is(err, media.ErrLibraryInUse) {
		t.Errorf("%v", err)
	}
	db := openFile(t, file)
	defer db.Close()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM media_tag_by_category WHERE tag_label = 'late'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("%d late tags, %v", n, err)
	}
	if exists(file+media.BackupSuffix) || exists(file+".compact") {
		t.Error("files left behind")
	}
}

// Until the new file is safely on the disk, nobody can write to the old one.
func TestConvertHoldsTheLibrary(t *testing.T) {
	file := filledLibrary(t)
	asked := false
	media.SetBeforeSync(t, func() {
		asked = true
		db, err := sql.Open("sqlite", file+"?_pragma=busy_timeout=0")
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := db.Exec(`UPDATE media SET elo = 1`); err == nil {
			t.Error("it could be written to")
		}
	})
	if err := convert(t, file); err != nil || !asked {
		t.Error(asked, err)
	}
}

func TestConvertKeepsTheLibraryThatWasLeft(t *testing.T) {
	file := filledLibrary(t)
	if err := convert(t, file); err != nil {
		t.Fatal(err)
	}
	if err := media.GoBack(file); err != nil {
		t.Fatal(err)
	}
	left, err := os.ReadFile(file + ".compact")
	if err != nil {
		t.Fatal(err)
	}
	if err := convert(t, file); err == nil || !strings.Contains(err.Error(), ".compact") {
		t.Errorf("converted over it: %v", err)
	}
	if now, err := os.ReadFile(file + ".compact"); err != nil || !bytes.Equal(now, left) {
		t.Errorf("it is gone or changed: %v", err)
	}
}

func TestFinishSwitchWithOnlyTheOldLibrary(t *testing.T) {
	file := filledLibrary(t)
	if err := os.Rename(file, file+media.BackupSuffix); err != nil {
		t.Fatal(err)
	}
	if err := media.FinishSwitch(file); err != nil || !exists(file) {
		t.Errorf("not put back: %v", err)
	}
}

func TestConvertCountsItsSteps(t *testing.T) {
	var last, of int
	if err := media.ConvertLibrary(context.Background(), filledLibrary(t), func(_ string, n, all int) { last, of = n, all }); err != nil || last != of {
		t.Errorf("ended at %d of %d, %v", last, of, err)
	}
}

// Between the two renames another program can open the library, find none and
// make an empty one. Neither copy may be deleted then.
func TestConvertKeepsBothWhenTheNameIsTaken(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("elsewhere a rename replaces a file that is open")
	}
	for name, run := range map[string]func(testing.TB, string) error{"convert": convert, "restore": restore} {
		t.Run(name, func(t *testing.T) {
			file := filledLibrary(t)
			if name == "restore" {
				file = compactLibrary(t)
			}
			media.SetBetweenRenames(t, func() {
				exec(t, openFile(t, file), `CREATE TABLE IF NOT EXISTS mine (x)`)
			})
			err := run(t, file)
			if err == nil || !strings.Contains(err.Error(), file+".compact") || !strings.Contains(err.Error(), file+media.BackupSuffix) {
				t.Errorf("the error doesn't name the files: %v", err)
			}
			if !exists(file+".compact") || !exists(file+media.BackupSuffix) {
				t.Error("a copy is gone")
			}
		})
	}
}
