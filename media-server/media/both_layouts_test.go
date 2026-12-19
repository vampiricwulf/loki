package media_test

import (
	"context"
	"database/sql"
	"encoding/base64"
	"strings"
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

// Jobs select their files with the query language, which has to find the same
// ones on both layouts, from the tables behind the view.
func TestJobQueriesOnBothLayouts(t *testing.T) {
	line := func(preds string) string { return `line:"` + base64.RawURLEncoding.EncodeToString([]byte(preds)) + `"` }
	queries := []string{
		`tag:cat`, `tag:"black cat"`, `NOT tag:cat`, `category:Other`, `tag:cat AND category:Other`, `tags:none`,
		`tagcount:>1`, `tagcount:0`, `tag:c*`,
		line(`[{"type":"tag","value":"cat"}]`),
		line(`[{"type":"tagword","value":"cat"},{"type":"tag","value":"dog","exclude":true}]`),
		line(`[{"type":"term","value":"cat","any":true},{"type":"category","value":"Other","any":true}]`),
		line(`[{"type":"tag","value":"BLACK_CAT","unresolved":true}]`),
	}
	found := map[string]string{}
	mediatest.BothLayouts(t, func(t *testing.T, db *sql.DB) {
		for _, s := range []string{
			`INSERT INTO category (label) VALUES ('General'), ('Other')`,
			`INSERT INTO tag (label, category_label) VALUES ('cat', 'General'), ('black cat', 'General'), ('dog', 'Other')`,
			`INSERT INTO media (path) VALUES ('/1.jpg'), ('/2.jpg'), ('/cat.jpg'), ('/4.jpg')`,
			`INSERT INTO media_tag_by_category (media_path, tag_label, category_label, time_stamp) VALUES
				('/1.jpg', 'cat', 'General', 0), ('/1.jpg', 'dog', 'Other', 0), ('/2.jpg', 'black cat', 'General', 0), ('/2.jpg', 'dog', 'Other', 1.5)`,
		} {
			if _, err := db.Exec(s); err != nil {
				t.Fatal(err)
			}
		}
		some := 0
		for _, q := range queries {
			paths, err := media.GetPathsByQuery(db, q)
			if err != nil {
				t.Fatalf("%s: %v", q, err)
			}
			items, _, _, err := media.GetItems(db, 0, 50, q)
			if err != nil || len(items) != len(paths) {
				t.Errorf("%s: %d items for %d paths, %v", q, len(items), len(paths), err)
			}
			some += len(paths)
			got := strings.Join(paths, " ")
			if want, ok := found[q]; ok && got != want {
				t.Errorf("%s: %q on one layout, %q on the other", q, got, want)
			}
			found[q] = got
		}
		if some < len(queries) {
			t.Errorf("the queries found only %d files", some)
		}
	})
}
