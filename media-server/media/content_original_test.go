package media_test

import (
	"database/sql"
	"testing"

	"github.com/stevecastle/shrike/media"
	"github.com/stevecastle/shrike/media/mediatest"
)

func TestTheBytesAnOptimizedFileHadAreRemembered(t *testing.T) {
	mediatest.BothLayouts(t, func(t *testing.T, db *sql.DB) {
		first, second, third := media.ContentKey{Size: 9, Head: "a"}, media.ContentKey{Size: 7, Head: "b"}, media.ContentKey{Size: 5, Head: "c"}
		for _, step := range [][2]media.ContentKey{{first, second}, {second, third}, {third, third}} {
			if err := media.RememberOriginal(db, step[0], step[1]); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := db.Exec(`INSERT INTO content (id, size, head) VALUES (4, 5, 'c'); INSERT INTO media (path, content_id) VALUES ('a.gif', 4)`); err != nil {
			t.Fatal(err)
		}
		// Both of what it was, and not what it is.
		for key, want := range map[media.ContentKey]bool{first: true, second: true, third: false} {
			content, now, found, err := media.OptimizedContent(db, key)
			if err != nil || found != want || (found && (content != 4 || now != third)) {
				t.Errorf("%+v: content %d, now %+v, found %v (%v)", key, content, now, found, err)
			}
		}
		// Forgotten with the content.
		if _, err := db.Exec(`DELETE FROM media`); err != nil {
			t.Fatal(err)
		}
		if _, err := media.SweepContent(db); err != nil {
			t.Fatal(err)
		}
		var left int
		if err := db.QueryRow(`SELECT COUNT(*) FROM content_original`).Scan(&left); err != nil || left != 0 {
			t.Errorf("%d left (%v)", left, err)
		}
	})
}
