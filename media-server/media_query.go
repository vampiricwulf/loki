// media-server/media_query.go
package main

import (
	"encoding/json"
	"strings"

	"github.com/stevecastle/shrike/media"
)

// BlendNode is one extra component of a composite similarity predicate: an
// additional library image ("image" = media path), captured region ("clip" =
// PNG data URL), or free text ("text") merged into the query vector alongside
// the predicate's own value. Negative nodes steer the query away.
type BlendNode struct {
	Kind     string   `json:"kind"` // "image" | "clip" | "text"
	Value    string   `json:"value"`
	Weight   *float64 `json:"weight"` // 0..1 magnitude; nil = 1
	Negative bool     `json:"negative"`
}

// Predicate mirrors src/renderer/query/types.ts Predicate.
type Predicate struct {
	Type    string `json:"type"` // tag|term|tagword|title|category|path|description|hash|similar|visual|clip
	Value   string `json:"value"`
	Exclude bool   `json:"exclude"`
	Join    string `json:"join"` // "AND" | "OR" | "" (empty falls back to mode)
	// The search line (mode "LINE"). Any marks a ~term: at least one of them
	// has to match. Namespace limits a tag/tagword to one category, in any
	// case. Unresolved is a tag typed as exact that isn't spelled like any
	// known label: it is looked up ignoring case and space/underscore.
	Any        bool   `json:"any,omitempty"`
	Namespace  string `json:"namespace,omitempty"`
	Unresolved bool   `json:"unresolved,omitempty"`
	// Blended search (similar/clip only): free text mixed into the image query
	// and its share of the blend, 0..1 (0 = pure image, 1 = pure text). A nil
	// TextWeight with Text set defaults to an even 0.5 blend. Legacy single-
	// text form — new clients send Nodes instead.
	Text       string   `json:"text"`
	TextWeight *float64 `json:"textWeight"`
	// Composite similarity (similar/clip/visual): extra image/clip/text nodes
	// merged with the base value into ONE query vector (embedvec.Combine).
	Nodes []BlendNode `json:"nodes"`
	// BlendMode selects how a multi-node composite is scored: "" or "blend" =
	// one combined centroid vector (average-of-similarities semantics);
	// "shared" = must-match-all (tasks.SearchBySharedConcept), which zeroes in
	// on what the positive nodes have in common.
	BlendMode string `json:"blendMode"`
	// Limit (similar/visual/clip/face) caps how many of the most similar
	// items the predicate resolves to; 0 = the default (1000). The chip's
	// "widen" button raises it 1000 at a time.
	Limit    int      `json:"limit,omitempty"`
	Resolved []string `json:"-"` // visual predicates (similar/visual/clip): paths resolved by the handler before BuildMediaQuery
}

// inListMax is the largest resolved similarity set bound as individual IN
// parameters; bigger sets (a widened chip) go in as one json_each array.
const inListMax = 1000

// Columns returned for the library list. media.description is intentionally
// NOT selected (large text the list view doesn't use; the detail view fetches
// it on demand) — it's still available as a WHERE filter via clauseFor. The
// renderer sorts results, so queries emit no ORDER BY. Mirror of query-sql.ts.
const baseColumns = "media.path, media.elo, media.height, media.width"

// Tag columns are NULL for category-driven / no-tag queries. battles and modified_ms ride at
// the end (battle-mode pairing needs per-item match counts); every consumer
// of these column lists joins `media`.
const nullTagCols = "NULL AS weight, NULL AS tag_label, NULL AS time_stamp, COALESCE(media.mtime, 0) AS created_at, " +
	"media.battles AS battles, COALESCE(media.mtime, 0) AS modified_ms"

// mtimeMsSQL is the expression every media-item query emits into the
// created_at slot, which the item JSON sends to the viewer as mtimeMs (its
// date sort key): the file's recorded modification time, falling back for
// rows that don't have one yet to when the matched tag was applied, else 0.
// mediaAlias names the joined media table, createdAt the tag row's column.
//
// Tag rows carry created_at in Unix seconds when written by this server and
// in milliseconds when written by the desktop app, so the fallback is brought
// to ms either way — otherwise an unstamped row would land in 1970 next to
// real mtimes (anything under 1e11 can only be seconds: as ms it is 1973).
func mtimeMsSQL(mediaAlias, createdAt string) string {
	return "COALESCE(" + mediaAlias + ".mtime, CASE WHEN " + createdAt + " < 100000000000 THEN " +
		createdAt + " * 1000 ELSE " + createdAt + " END, 0)"
}

// Aliased column list for the index-driven paths, matching the TS builder so
// the handler scans the same 10 columns by position regardless of path:
// path, elo, height, width, weight, tag_label, time_stamp, created_at, battles, modified_ms.
var drivenColumns = "mtcw.media_path AS path, media.elo AS elo, media.height AS height, " +
	"media.width AS width, mtcw.weight AS weight, mtcw.tag_label AS tag_label, " +
	"mtcw.time_stamp AS time_stamp, " + mtimeMsSQL("media", "mtcw.created_at") + " AS created_at, media.battles AS battles, COALESCE(media.mtime, 0) AS modified_ms"

func clauseFor(p Predicate, params *[]any) string {
	like := "%" + p.Value + "%"
	switch p.Type {
	case "term", "tagword", "title":
		var clause string
		var args []any
		switch p.Type {
		case "term":
			clause, args = media.TermSQL(p.Value, "media.path")
		case "tagword":
			clause, args = media.TagWordSQL(p.Value, p.Namespace, "media.path")
		default:
			clause, args = media.TitleSQL(p.Value, "media.path")
		}
		*params = append(*params, args...)
		if p.Exclude {
			return "(NOT " + clause + ")"
		}
		return clause
	case "tag":
		if p.Namespace != "" || p.Unresolved {
			clause, args := media.TagExactSQL(p.Value, p.Namespace, "media.path")
			*params = append(*params, args...)
			if p.Exclude {
				return "(NOT " + clause + ")"
			}
			return clause
		}
		*params = append(*params, p.Value)
		if p.Exclude {
			return "(NOT EXISTS (SELECT 1 FROM media_tag_by_category mtc WHERE mtc.media_path = media.path AND mtc.tag_label = ?))"
		}
		return "(EXISTS (SELECT 1 FROM media_tag_by_category mtc WHERE mtc.media_path = media.path AND mtc.tag_label = ?))"
	case "category":
		*params = append(*params, p.Value)
		if p.Exclude {
			return "(NOT EXISTS (SELECT 1 FROM media_tag_by_category mtc WHERE mtc.media_path = media.path AND mtc.category_label = ?))"
		}
		return "(EXISTS (SELECT 1 FROM media_tag_by_category mtc WHERE mtc.media_path = media.path AND mtc.category_label = ?))"
	case "path":
		*params = append(*params, like)
		if p.Exclude {
			return "(media.path NOT LIKE ?)"
		}
		return "(media.path LIKE ?)"
	case "description":
		*params = append(*params, like)
		if p.Exclude {
			return "(media.description NOT LIKE ?)"
		}
		return "(media.description LIKE ?)"
	case "hash":
		*params = append(*params, like)
		if p.Exclude {
			return "(media.hash NOT LIKE ?)"
		}
		return "(media.hash LIKE ?)"
	case "orientation":
		// orientation:landscape / portrait / square — compares the stored
		// media dimensions. Items with missing or zero width/height have no
		// known orientation: they never match an include, and an exclude
		// keeps them (excluding "landscape" should not hide unscanned items).
		// Unknown values match nothing. Mirror of query-sql.ts.
		var cmp string
		switch strings.ToLower(p.Value) {
		case "landscape":
			cmp = ">"
		case "portrait":
			cmp = "<"
		case "square":
			cmp = "="
		default:
			if p.Exclude {
				return "(1=1)"
			}
			return "(1=0)"
		}
		oriented := "(media.width > 0 AND media.height > 0 AND media.width " + cmp + " media.height)"
		if p.Exclude {
			return "(NOT " + oriented + ")"
		}
		return oriented
	case "dupe":
		// dupe:<group id> — the active members of one duplicate-candidate
		// group (the Duplicates panel's "view in library"); dupe:pending —
		// every item still waiting on a review; dupe:any — every grouped
		// item, dismissed groups included. Mirror of query-sql.ts. Unknown
		// values match nothing rather than everything.
		clause, args, ok := media.DuplicatePredicateSQL(p.Value, "media.path")
		*params = append(*params, args...)
		if !ok {
			if p.Exclude {
				return "(1=1)"
			}
			return "(1=0)"
		}
		if p.Exclude {
			return "(NOT " + clause + ")"
		}
		return clause
	case "faces":
		// faces:ungrouped — media whose detected faces are ALL still
		// unassigned (the People panel's Ungrouped card). One grouped face
		// disqualifies the item — it already carries a person tag, and
		// secondary detections used to drag such media into this view.
		// Unknown values match nothing rather than everything.
		if strings.EqualFold(p.Value, "ungrouped") {
			const ungroupedOnly = "(EXISTS (SELECT 1 FROM face f WHERE f.media_path = media.path AND COALESCE(f.person_id, 0) = 0)" +
				" AND NOT EXISTS (SELECT 1 FROM face g WHERE g.media_path = media.path AND COALESCE(g.person_id, 0) <> 0))"
			if p.Exclude {
				return "(NOT " + ungroupedOnly + ")"
			}
			return ungroupedOnly
		}
		if p.Exclude {
			return "(1=1)"
		}
		return "(1=0)"
	case "similar", "visual", "clip", "face":
		// Resolved is the path set produced by the handler (similarity search).
		// Empty set: an include matches nothing; an exclude removes nothing.
		if len(p.Resolved) == 0 {
			if p.Exclude {
				return "(1=1)"
			}
			return "(1=0)"
		}
		var set string
		if len(p.Resolved) > inListMax {
			// A widened similarity set can pass SQLite's bound-variable cap
			// (32766): bind it as ONE JSON array instead.
			b, _ := json.Marshal(p.Resolved)
			*params = append(*params, string(b))
			set = "SELECT value FROM json_each(?)"
		} else {
			ph := make([]string, len(p.Resolved))
			for i, rp := range p.Resolved {
				ph[i] = "?"
				*params = append(*params, rp)
			}
			set = strings.Join(ph, ", ")
		}
		if p.Exclude {
			return "(media.path NOT IN (" + set + "))"
		}
		return "(media.path IN (" + set + "))"
	}
	return ""
}

// isIncludeTag: a predicate that names one label, so it can drive a query from
// the tag index and supply its weight and timestamp columns.
func isIncludeTag(p Predicate) bool {
	return p.Type == "tag" && !p.Exclude && p.Namespace == "" && !p.Unresolved
}
func isIncludeCat(p Predicate) bool { return p.Type == "category" && !p.Exclude }

// andJoin joins clauses for the conjunct "rest" of an intersection fast path.
func andJoin(preds []Predicate, params *[]any) string {
	clauses := []string{}
	for _, p := range preds {
		clauses = append(clauses, clauseFor(p, params))
	}
	return strings.Join(clauses, " AND ")
}

// mediaScan is the always-correct path: scan media and combine clauses
// LEFT-TO-RIGHT with the given connectors (connectors[i] joins valid[i+1]),
// parenthesized left-associatively to match how the chips read. Surfaces tag
// columns via a LEFT JOIN on the first include-tag (if any).
func mediaScan(valid []Predicate, connectors []string) (string, []any) {
	primaryTag := ""
	for _, p := range valid {
		if isIncludeTag(p) {
			primaryTag = p.Value
			break
		}
	}
	params := []any{}
	var selectClause string
	if primaryTag != "" {
		selectClause = "SELECT " + baseColumns +
			", mtcw.weight AS weight, mtcw.tag_label AS tag_label, mtcw.time_stamp AS time_stamp, " + mtimeMsSQL("media", "mtcw.created_at") + " AS created_at" +
			", media.battles AS battles, COALESCE(media.mtime, 0) AS modified_ms" +
			" FROM media LEFT JOIN media_tag_by_category mtcw ON mtcw.media_path = media.path AND mtcw.tag_label = ?"
		params = append(params, primaryTag)
	} else {
		selectClause = "SELECT " + baseColumns + ", " + nullTagCols + " FROM media"
	}
	expr := clauseFor(valid[0], &params)
	for i := 1; i < len(valid); i++ {
		expr = "(" + expr + " " + connectors[i-1] + " " + clauseFor(valid[i], &params) + ")"
	}
	return selectClause + " WHERE " + expr, params
}

// lineClause is clauseFor with the search line's reading of the text filters:
// the value is literal (no % or _ wildcards), and excluding one keeps the items
// that have no such text (or no known size, for orientation) at all.
func lineClause(p Predicate, params *[]any) string {
	switch p.Type {
	case "path", "description", "hash":
		*params = append(*params, "%"+media.EscapeLike(p.Value)+"%")
		clause := "COALESCE(media." + p.Type + " LIKE ? ESCAPE '\\', 0)"
		if p.Exclude {
			return "(NOT " + clause + ")"
		}
		return "(" + clause + ")"
	case "orientation":
		if p.Exclude {
			p.Exclude = false
			return "(NOT COALESCE(" + clauseFor(p, params) + ", 0))"
		}
	}
	return clauseFor(p, params)
}

// buildLineQuery combines the predicates of a search line: every plain one,
// none of the excluded ones, and at least one of those marked Any. Order and
// Join don't matter. A plain exact tag drives the query from the tag index and
// supplies the tag columns, exactly as an all-AND query does.
func buildLineQuery(valid []Predicate) (string, []any) {
	anyOf := []Predicate{}
	rest := []Predicate{}
	for _, p := range valid {
		if p.Any && !p.Exclude {
			anyOf = append(anyOf, p)
		} else {
			rest = append(rest, p)
		}
	}
	if len(rest) == 0 {
		allTags := true
		for _, p := range anyOf {
			allTags = allTags && isIncludeTag(p)
		}
		if allTags {
			// "Any of these exact tags" is the union search.
			union := make([]Predicate, len(anyOf))
			for i, p := range anyOf {
				union[i] = Predicate{Type: "tag", Value: p.Value, Join: "OR"}
			}
			sql, params := BuildMediaQuery(union, "OR")
			if len(union) > 1 {
				// One row per file, not one per tag it carries.
				sql += " GROUP BY mtcw.media_path"
			}
			return sql, params
		}
	}

	takeDriver := func(is func(Predicate) bool) (Predicate, bool) {
		for i, p := range rest {
			if is(p) {
				rest = append(append([]Predicate{}, rest[:i]...), rest[i+1:]...)
				return p, true
			}
		}
		return Predicate{}, false
	}
	params := []any{}
	conjuncts := []string{}
	sql := "SELECT " + baseColumns + ", " + nullTagCols + " FROM media"
	if p, ok := takeDriver(isIncludeTag); ok {
		sql = "SELECT " + drivenColumns +
			" FROM media_tag_by_category mtcw LEFT JOIN media ON media.path = mtcw.media_path"
		params = append(params, p.Value)
		conjuncts = append(conjuncts, "mtcw.tag_label = ?")
	} else if p, ok := takeDriver(isIncludeCat); ok {
		sql = "SELECT " + baseColumns + ", " + nullTagCols +
			" FROM (SELECT DISTINCT media_path FROM media_tag_by_category WHERE category_label = ?) cat" +
			" JOIN media ON media.path = cat.media_path"
		params = append(params, p.Value)
	}
	for _, p := range rest {
		conjuncts = append(conjuncts, lineClause(p, &params))
	}
	if len(anyOf) > 0 {
		alts := make([]string, len(anyOf))
		for i, p := range anyOf {
			if isIncludeTag(p) {
				// As a set rather than a lookup per file: nothing narrows the
				// scan before this group runs.
				params = append(params, p.Value)
				alts[i] = "(media.path IN (SELECT media_path FROM media_tag_by_category WHERE tag_label = ?))"
				continue
			}
			alts[i] = lineClause(p, &params)
		}
		conjuncts = append(conjuncts, "("+strings.Join(alts, " OR ")+")")
	}
	if len(conjuncts) > 0 {
		sql += " WHERE " + strings.Join(conjuncts, " AND ")
	}
	return sql, params
}

// BuildMediaQuery returns SQL + params. Predicates combine LEFT-TO-RIGHT: the
// first is the base, each subsequent predicate's Join connects it to the
// running result. Homogeneous all-AND / all-OR get index-driven fast paths;
// mixed operators fall back to a correct media scan. Mode "LINE" combines by
// role instead, see buildLineQuery. Mirror of query-sql.ts.
func BuildMediaQuery(predicates []Predicate, mode string) (string, []any) {
	valid := []Predicate{}
	for _, p := range predicates {
		if p.Value != "" {
			valid = append(valid, p)
		}
	}

	if len(valid) == 0 {
		return "SELECT " + baseColumns + ", " + nullTagCols + " FROM media", []any{}
	}
	if mode == "LINE" {
		return buildLineQuery(valid)
	}

	defaultJoin := "AND"
	if mode == "OR" {
		defaultJoin = "OR"
	}
	joinOf := func(p Predicate) string {
		if p.Join == "AND" || p.Join == "OR" {
			return p.Join
		}
		return defaultJoin
	}

	// Connectors join each predicate after the first to the running result.
	connectors := []string{}
	for i := 1; i < len(valid); i++ {
		connectors = append(connectors, joinOf(valid[i]))
	}
	allOr := len(connectors) > 0
	for _, c := range connectors {
		if c != "OR" {
			allOr = false
		}
	}
	allAnd := true
	for _, c := range connectors {
		if c != "AND" {
			allAnd = false
		}
	}

	allTags := true
	allCats := true
	for _, p := range valid {
		if !isIncludeTag(p) {
			allTags = false
		}
		if !isIncludeCat(p) {
			allCats = false
		}
	}

	// ---- Union (all-OR) via an indexed IN lookup ----
	if allOr && allTags {
		params := []any{}
		placeholders := []string{}
		for _, p := range valid {
			params = append(params, p.Value)
			placeholders = append(placeholders, "?")
		}
		sql := "SELECT " + drivenColumns +
			" FROM media_tag_by_category mtcw LEFT JOIN media ON media.path = mtcw.media_path" +
			" WHERE mtcw.tag_label IN (" + strings.Join(placeholders, ", ") + ")"
		return sql, params
	}
	if allOr && allCats {
		params := []any{}
		placeholders := []string{}
		for _, p := range valid {
			params = append(params, p.Value)
			placeholders = append(placeholders, "?")
		}
		sql := "SELECT media.path AS path, media.elo AS elo, media.height AS height, media.width AS width, " +
			nullTagCols +
			" FROM (SELECT DISTINCT media_path FROM media_tag_by_category WHERE category_label IN (" +
			strings.Join(placeholders, ", ") + ")) cat" +
			" JOIN media ON media.path = cat.media_path"
		return sql, params
	}

	// ---- Intersection (single predicate or all-AND): drive from an indexed
	//      tag/category with the rest as AND conjuncts ----
	if allAnd {
		driveIdx := -1
		for i := range valid {
			if isIncludeTag(valid[i]) {
				driveIdx = i
				break
			}
		}
		if driveIdx >= 0 {
			params := []any{valid[driveIdx].Value}
			rest := []Predicate{}
			for i := range valid {
				if i != driveIdx {
					rest = append(rest, valid[i])
				}
			}
			restWhere := andJoin(rest, &params)
			extra := ""
			if restWhere != "" {
				extra = " AND " + restWhere
			}
			sql := "SELECT " + drivenColumns +
				" FROM media_tag_by_category mtcw LEFT JOIN media ON media.path = mtcw.media_path" +
				" WHERE mtcw.tag_label = ?" + extra
			return sql, params
		}
		catIdx := -1
		for i := range valid {
			if isIncludeCat(valid[i]) {
				catIdx = i
				break
			}
		}
		if catIdx >= 0 {
			params := []any{valid[catIdx].Value}
			rest := []Predicate{}
			for i := range valid {
				if i != catIdx {
					rest = append(rest, valid[i])
				}
			}
			restWhere := andJoin(rest, &params)
			where := ""
			if restWhere != "" {
				where = " WHERE " + restWhere
			}
			sql := "SELECT media.path AS path, media.elo AS elo, media.height AS height, media.width AS width, " +
				nullTagCols +
				" FROM (SELECT DISTINCT media_path FROM media_tag_by_category WHERE category_label = ?) cat" +
				" JOIN media ON media.path = cat.media_path" + where
			return sql, params
		}
		// No drivable tag/category (paths/hash/excludes only) → AND media scan.
		return mediaScan(valid, connectors)
	}

	// ---- Mixed AND/OR operators → correct left-to-right media scan ----
	return mediaScan(valid, connectors)
}
