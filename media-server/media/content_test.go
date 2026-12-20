package media_test

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/stevecastle/shrike/media"
	"github.com/stevecastle/shrike/media/mediatest"
)

func TestContentSchemaInBothLayouts(t *testing.T) {
	mediatest.BothLayouts(t, func(t *testing.T, db *sql.DB) {
		if !media.HasContentColumns(db) {
			t.Fatal("a new library has no content columns")
		}
		if _, err := db.Exec(`INSERT INTO content (size, head) VALUES (5, 'h');
			INSERT INTO media (path, content_id, seen_size, seen_mtime, seen_file) VALUES ('a', 1, 5, 7, '1:2'), ('b', NULL, NULL, NULL, NULL)`); err != nil {
			t.Fatal(err)
		}
		// Two contents can share a size and a head only with different whole-file hashes.
		if _, err := db.Exec(`INSERT INTO content (size, head) VALUES (5, 'h')`); err == nil {
			t.Error("a second content with the same size and head was accepted")
		}
		if _, err := db.Exec(`INSERT INTO content (size, head, whole) VALUES (5, 'h', 'w')`); err != nil {
			t.Error(err)
		}
		// Again, as every start of the server does.
		if err := media.InitializeSchema(db); err != nil {
			t.Fatal(err)
		}
		swept, err := media.SweepContent(db)
		if err != nil || swept != 1 {
			t.Errorf("swept %d (%v), want the one content nothing points at", swept, err)
		}
		var left int
		if err := db.QueryRow(`SELECT id FROM content`).Scan(&left); err != nil || left != 1 {
			t.Errorf("content left: %d (%v)", left, err)
		}
	})
}

// A library made by a build before this one gets the columns when it is opened.
func TestContentColumnsAreAddedToAnOlderLibrary(t *testing.T) {
	mediatest.BothLayouts(t, func(t *testing.T, db *sql.DB) {
		for _, stmt := range []string{`DROP INDEX idx_media_content`, `DROP INDEX idx_media_seen_file`, `DROP INDEX idx_media_no_content`, `DROP TABLE content`,
			`ALTER TABLE media DROP COLUMN content_id`, `ALTER TABLE media DROP COLUMN seen_size`,
			`ALTER TABLE media DROP COLUMN seen_mtime`, `ALTER TABLE media DROP COLUMN seen_file`} {
			if _, err := db.Exec(stmt); err != nil {
				t.Fatalf("%s: %v", stmt, err)
			}
		}
		if media.HasContentColumns(db) {
			t.Fatal("still there")
		}
		if err := media.InitializeSchema(db); err != nil {
			t.Fatal(err)
		}
		if !media.HasContentColumns(db) {
			t.Error("not added")
		}
	})
}

func TestPathGone(t *testing.T) {
	dir := t.TempDir()
	there := filepath.Join(dir, "a.png")
	if err := os.WriteFile(there, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if media.PathGone(there) {
		t.Error("a file that is there counts as gone")
	}
	if !media.PathGone(filepath.Join(dir, "b.png")) {
		t.Error("a missing file in a folder that is there doesn't count as gone")
	}
	if media.PathGone("s3://bucket/a.png") {
		t.Error("an s3 item counts as gone")
	}
	// A drive that isn't there says nothing about its files.
	if media.PathGone(`\\no-such-host-loki-test\share\a.png`) && os.PathSeparator == '\\' {
		t.Error("a file on a share that can't be reached counts as gone")
	}
}

func TestIsBareEntry(t *testing.T) {
	mediatest.BothLayouts(t, func(t *testing.T, db *sql.DB) {
		if _, err := db.Exec(`INSERT INTO media (path, size, mtime, hash) VALUES ('new', 5, 7, 'h'), ('tagged', 5, 7, 'h'), ('seen', 5, 7, 'h'), ('described', 5, 7, 'h');
			INSERT INTO media_tag_by_category (media_path, tag_label, category_label, time_stamp) VALUES ('tagged', 'cat', 'General', 0);
			UPDATE media SET views = 2 WHERE path = 'seen';
			UPDATE media SET description = 'a cat' WHERE path = 'described'`); err != nil {
			t.Fatal(err)
		}
		for path, want := range map[string]bool{"new": true, "tagged": false, "seen": false, "described": false} {
			if got, err := media.IsBareEntry(db, path); err != nil || got != want {
				t.Errorf("%s: bare %v (%v), want %v", path, got, err, want)
			}
		}
	})
}
