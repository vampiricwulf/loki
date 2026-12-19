package media_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/stevecastle/shrike/media"
	"github.com/stevecastle/shrike/media/mediatest"
)

const tagged = `INSERT INTO media (path) VALUES ('/a/1.jpg'), ('/a/2.jpg'), ('/b/3.jpg');
	INSERT INTO media_tag_by_category VALUES ('/a/1.jpg', 'cat', 'General', NULL, 0, 1), ('/a/1.jpg', 'dog', 'General', NULL, 2.5, 1),
		('/a/2.jpg', 'cat', 'General', NULL, 0, 1), ('/b/3.jpg', 'cat', 'General', NULL, 0, 1);`

func count(t *testing.T, db *sql.DB, where string) (n int) {
	t.Helper()
	if err := db.QueryRow(`SELECT COUNT(*) FROM media_tag_by_category WHERE ` + where).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestRemovingItemsReportsTheirTags(t *testing.T) {
	mediatest.BothLayouts(t, func(t *testing.T, db *sql.DB) {
		if _, err := db.Exec(tagged); err != nil {
			t.Fatal(err)
		}
		res, err := media.RemoveItemsFromDB(context.Background(), db, []string{"/a/1.jpg", "/a/2.jpg"})
		if err != nil || res.MediaItemsRemoved != 2 || res.TagsRemoved != 3 {
			t.Errorf("%+v, %v; want 2 items and 3 tags", res, err)
		}
		if n := count(t, db, `1`); n != 1 {
			t.Errorf("%d tags left, want 1", n)
		}
	})
}

func TestMovingReportsTheTags(t *testing.T) {
	mediatest.BothLayouts(t, func(t *testing.T, db *sql.DB) {
		if _, err := db.Exec(tagged); err != nil {
			t.Fatal(err)
		}
		for _, dry := range []bool{true, false} {
			res, err := media.MovePath(context.Background(), db, "/a", "/c", media.MoveOptions{Prefix: true, DryRun: dry})
			if err != nil {
				t.Fatal(err)
			}
			if n := res.Rows["media_tag_by_category.media_path"]; n != 3 || res.Total != 5 {
				t.Errorf("dry run %v: %d tag rows, total %d; want 3 and 5", dry, n, res.Total)
			}
		}
		if n := count(t, db, `media_path LIKE '/c/%'`); n != 3 {
			t.Errorf("%d tags moved, want 3", n)
		}
	})
}
