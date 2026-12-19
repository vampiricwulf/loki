package main

import (
	"database/sql"
	"fmt"
	"math/rand"
	"testing"
)

// searchGenerator makes up a small library and searches that fit it, with the
// names that have caused trouble: case, underscores, wildcards, other letters.
type searchGenerator struct {
	rn       *rand.Rand
	labels   []string
	category map[string]string
}

func newSearchGenerator(rn *rand.Rand) *searchGenerator {
	return &searchGenerator{
		rn:     rn,
		labels: []string{"cat", "Cat", "black_cat", "black cat", "dog (big)", "2b (nier:automata)", "sky", "rare"},
		category: map[string]string{"cat": "Suggested", "Cat": "Other", "black_cat": "Suggested", "black cat": "Other",
			"dog (big)": "Suggested", "2b (nier:automata)": "Other", "sky": "Suggested", "rare": "Scenes"},
	}
}

func (g *searchGenerator) pick(s ...string) string { return s[g.rn.Intn(len(s))] }

func (g *searchGenerator) path() string {
	return g.pick(`C:\Pics\`, `/photos/Cat 100%/`, `s3://b/x_y/`, `C:\Ünï\`) + g.pick("IMG_", "cat ", "Sky-", "é_") + fmt.Sprint(g.rn.Intn(40)) + ".jpg"
}

func (g *searchGenerator) orNull(v any) any {
	if g.rn.Intn(4) == 0 {
		return nil
	}
	return v
}

func (g *searchGenerator) taxonomy(t testing.TB, db *sql.DB) {
	for _, c := range []string{"Suggested", "Other", "Scenes"} {
		mustExec(t, db, `INSERT INTO category (label) VALUES (?)`, c)
	}
	for l, c := range g.category {
		mustExec(t, db, `INSERT INTO tag (label, category_label) VALUES (?, ?)`, l, c)
	}
}

// fill gives every library the same files and tags.
func (g *searchGenerator) fill(t testing.TB, db *sql.DB) {
	g.taxonomy(t, db)
	same := &searchGenerator{rand.New(rand.NewSource(11)), g.labels, g.category}
	for i := 0; i < 120; i++ {
		p := same.path()
		mustExec(t, db, `INSERT OR IGNORE INTO media (path, elo, height, width, mtime, battles, description) VALUES (?,?,?,?,?,?,?)`,
			p, same.orNull(1500.5), same.orNull(same.rn.Intn(3)*100), same.orNull(same.rn.Intn(3)*100), same.orNull(1700000000000+same.rn.Int63n(1000)), same.orNull(same.rn.Intn(5)), same.orNull("a cat"))
		for n := same.rn.Intn(4); n > 0; n-- {
			l := same.labels[same.rn.Intn(len(same.labels))]
			mustExec(t, db, `INSERT OR IGNORE INTO media_tag_by_category (media_path, tag_label, category_label, weight, time_stamp, created_at) VALUES (?,?,?,?,?,?)`,
				p, l, same.category[l], same.orNull(2.5), float64(same.rn.Intn(2)*same.rn.Intn(9)), pickCreated(same.rn))
		}
	}
}

func (g *searchGenerator) search() ([]Predicate, string) {
	preds := []Predicate{}
	for n := g.rn.Intn(5); n > 0; n-- {
		preds = append(preds, g.predicate())
	}
	return preds, g.pick("AND", "OR", "LINE", "")
}

func (g *searchGenerator) predicate() Predicate {
	rn, pick, labels, path := g.rn, g.pick, g.labels, g.path
	p := Predicate{Exclude: rn.Intn(4) == 0, Join: pick("", "AND", "OR"), Any: rn.Intn(4) == 0}
	switch rn.Intn(10) {
	case 0, 1, 2, 3:
		p.Type, p.Value = "tag", labels[rn.Intn(len(labels))]
		if rn.Intn(5) == 0 {
			p.Unresolved, p.Value = true, pick("CAT", "black_CAT", "nope")
		} else if rn.Intn(5) == 0 {
			p.Namespace = pick("suggested", "Other")
		}
	case 4:
		p.Type, p.Value, p.Namespace = "tagword", pick("cat", "NIER", "big", "100%"), pick("", "suggested")
	case 5:
		p.Type, p.Value = pick("title", "term"), pick("cat", "IMG 1", "_", "SKY", "É", "é", "%", ".jpg")
	case 6:
		p.Type, p.Value = "path", pick("pics", `C:\P`, "Cat 100", "x_y", "Ünï", "%")
	case 7:
		p.Type, p.Value = "orientation", pick("landscape", "Portrait", "square", "round")
		p.Exclude = p.Exclude && rn.Intn(2) == 0
	case 8:
		p.Type, p.Value = "category", pick("Suggested", "Other", "Scenes", "None")
	case 9:
		p.Type, p.Value, p.Resolved = "similar", "x", []string{path(), path(), path(), path()}
	}
	return p
}
