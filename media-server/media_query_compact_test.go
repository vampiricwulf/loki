package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/stevecastle/shrike/media"
	"github.com/stevecastle/shrike/media/mediatest"
)

// Random searches give the same rows on an ordinary library, through a compact
// one's view, and rewritten for its numbers.
func TestSearchesOnACompactLibrary(t *testing.T) {
	ordinary, compact := mediatest.NewLibrary(t, false), mediatest.NewLibrary(t, true)
	rn := rand.New(rand.NewSource(3))
	g := newSearchGenerator(rn)
	for _, db := range []*sql.DB{ordinary, compact} {
		g.fill(t, db)
	}
	rowsOf := func(db *sql.DB, query string, args []any, pathsOnly bool) string {
		res, err := db.Query(query, args...)
		if err != nil {
			t.Fatalf("%v in\n%s", err, query)
		}
		defer res.Close()
		items, err := collectMediaRows(res, scanQueryItem)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(itemLines(t, items, pathsOnly), "\n")
	}
	for i := 0; i < 1500; i++ {
		preds, mode := g.search()
		query, args := BuildMediaQuery(preds, mode)
		fast := media.SearchSQL(compact, query)
		if strings.Contains(fast, "media_tag_by_category") || media.SearchSQL(ordinary, query) != query {
			t.Fatalf("not rewritten as it should be:\n%s", fast)
		}
		pathsOnly := strings.Contains(query, "GROUP BY")
		want := rowsOf(ordinary, query, args, pathsOnly)
		for name, sql := range map[string]string{"view": query, "numbers": fast} {
			if got := rowsOf(compact, sql, args, pathsOnly); got != want {
				b, _ := json.Marshal(preds)
				t.Fatalf("%s: mode %q %s\n%s\ngot\n%s\nwant\n%s", name, mode, b, sql, got, want)
			}
		}
	}
}

// The counts are answered from the tables behind the view too.
func TestCountsOnACompactLibrary(t *testing.T) {
	ordinary, compact := mediatest.NewLibrary(t, false), mediatest.NewLibrary(t, true)
	for _, db := range []*sql.DB{ordinary, compact} {
		newSearchGenerator(rand.New(rand.NewSource(3))).fill(t, db)
		// Labelled with a category that its tag isn't in, and with one that is gone.
		mustExec(t, db, `UPDATE media_tag_by_category SET category_label = 'Scenes' WHERE tag_label = 'sky' AND time_stamp > 0`)
		mustExec(t, db, `DELETE FROM tag WHERE label = 'rare'`)
	}
	count := func(db *sql.DB, handler func(*Dependencies) http.HandlerFunc, method, url, body string) string {
		rec := httptest.NewRecorder()
		handler(&Dependencies{DB: db})(rec, httptest.NewRequest(method, url, strings.NewReader(body)))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s %s: %d %s", method, url, rec.Code, rec.Body)
		}
		return rec.Body.String()
	}
	for _, label := range []string{"cat", "Cat", "sky", "rare", "none"} {
		if a, b := count(ordinary, lokiTagCountHandler, "POST", "/", `{"label":"`+label+`"}`), count(compact, lokiTagCountHandler, "POST", "/", `{"label":"`+label+`"}`); a != b {
			t.Errorf("tag %s: %s on compact, %s on ordinary", label, b, a)
		}
	}
	for _, category := range []string{"Suggested", "Other", "Scenes", "None"} {
		for _, limit := range []string{"", "&cap=5"} {
			url := "/?category=" + category + limit
			if a, b := count(ordinary, lokiCategoryCountHandler, "GET", url, ""), count(compact, lokiCategoryCountHandler, "GET", url, ""); a != b {
				t.Errorf("%s: %s on compact, %s on ordinary", url, b, a)
			}
		}
		a, err := readCategoryImpact(ordinary, category)
		b, err2 := readCategoryImpact(compact, category)
		if err != nil || err2 != nil || a != b {
			t.Errorf("impact of %s: %+v %v on compact, %+v %v on ordinary", category, b, err2, a, err)
		}
	}
	listed := func(db *sql.DB, query string, args ...any) (out []string) {
		rows, err := db.Query(media.SearchSQL(db, query), args...)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		cols, _ := rows.Columns()
		for rows.Next() {
			row, ptrs := make([]any, len(cols)), make([]any, len(cols))
			for i := range row {
				ptrs[i] = &row[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				t.Fatal(err)
			}
			out = append(out, fmt.Sprint(row...))
		}
		return out
	}
	for _, q := range []struct {
		sql  string
		args []any
	}{{media.SuggestTagsSQL, []any{"%A%", 25}}, {media.SuggestTagsSQL, []any{"%", 2}}, {media.SuggestCategoriesSQL, []any{"%e%", 25}}, {tagsPerFileSQL, nil}, {tagRowsSQL, nil}} {
		a, b := listed(ordinary, q.sql, q.args...), listed(compact, q.sql, q.args...)
		if q.sql == tagsPerFileSQL {
			slices.Sort(a)
			slices.Sort(b)
		}
		if len(a) == 0 || !slices.Equal(a, b) {
			t.Errorf("%s: %v on compact, %v on ordinary", q.sql, b, a)
		}
	}
	if a, b := count(ordinary, tagsListHandler, "GET", "/", ""), count(compact, tagsListHandler, "GET", "/", ""); a != b {
		t.Errorf("tag list: %s on compact, %s on ordinary", b, a)
	}
}

// The statements those counts use have to be ones the rewrites know.
func TestCountsAreRewritten(t *testing.T) {
	compact := mediatest.NewLibrary(t, true)
	for _, q := range []string{
		tagCountSQL, categoryCountSQL, categoryCountCappedSQL, categoryImpactSQL, tagsListSQL,
		media.SuggestTagsSQL, media.SuggestCategoriesSQL, tagsPerFileSQL, tagRowsSQL,
	} {
		if got := media.SearchSQL(compact, q); strings.Contains(got, "media_tag_by_category") || strings.Contains(got, "media_path") {
			t.Errorf("not rewritten: %s", got)
		}
	}
}
