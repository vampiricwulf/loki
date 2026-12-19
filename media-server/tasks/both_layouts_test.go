package tasks

import (
	"context"
	"database/sql"
	"testing"

	"github.com/stevecastle/shrike/media/mediatest"
)

// The home page counts a file once, when it gets its first tags.
func TestTaggingAFileCountsOnce(t *testing.T) {
	mediatest.BothLayouts(t, func(t *testing.T, db *sql.DB) {
		if _, err := db.Exec(`INSERT INTO category (label) VALUES ('Suggested'); INSERT INTO media (path) VALUES ('/a.jpg')`); err != nil {
			t.Fatal(err)
		}
		told := 0
		SetProgressNotifier(func(kind string, n int) {
			if kind == ProgressTags {
				told += n
			}
		})
		t.Cleanup(func() { SetProgressNotifier(func(string, int) {}) })
		for _, labels := range [][]string{{"cat", "dog"}, {"cat", "owl"}, {"cat"}} {
			tags := []TagInfo{}
			for _, l := range labels {
				tags = append(tags, TagInfo{Label: l, Category: "Suggested"})
			}
			if err := insertTagsForFile(db, "/a.jpg", tags); err != nil {
				t.Fatal(err)
			}
		}
		var rows int
		if err := db.QueryRow(`SELECT COUNT(*) FROM media_tag_by_category`).Scan(&rows); err != nil || rows != 3 || told != 1 {
			t.Errorf("%d tags (%v), told %d times; want 3 and once", rows, err, told)
		}
	})
}

// Thumbnails of tagged video moments are in use.
func TestThumbnailsOfTaggedMomentsAreKept(t *testing.T) {
	old := thumbScanChunk
	thumbScanChunk = 2
	t.Cleanup(func() { thumbScanChunk = old })
	mediatest.BothLayouts(t, func(t *testing.T, db *sql.DB) {
		if _, err := db.Exec(`INSERT INTO media (path) VALUES ('/a.mp4'), ('/b.mp4');
			INSERT INTO media_tag_by_category VALUES ('/a.mp4', 'cat', 'G', NULL, 1.5, 1), ('/a.mp4', 'dog', 'G', NULL, 1.5, 1), ('/a.mp4', 'dog', 'G', NULL, 7, 1),
				('/a.mp4', 'cat', 'G', NULL, 0, 1), ('/a.mp4', 'cat', 'G', NULL, 9, 1), ('/b.mp4', 'cat', 'G', NULL, 1.5, 1)`); err != nil {
			t.Fatal(err)
		}
		st, err := markLiveThumbnails(context.Background(), db, &thumbCacheIndex{}, true)
		if err != nil || st.Timestamps != 4 {
			t.Errorf("%d moments, %v; want 4", st.Timestamps, err)
		}
	})
}
