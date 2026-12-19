package media

import (
	"encoding/base64"
	"encoding/json"
	"strings"
)

// Clauses behind the viewer's search line. The library search
// (BuildMediaQuery) and the job query language (search.go) both use them, so a
// job started from a search runs on the files that search shows. The desktop
// app has its own copy in src/main/line-sql.ts, held to the same statements by
// testdata/line-search-sql.json.
//
// Tags are matched in the tag table first (thousands of rows) and only then
// looked up in the assignments (millions) through their index.

// wordBreaks are the characters after which a new word starts inside a tag, so
// "nier" finds "2b (nier:automata)". Underscores are turned into spaces before
// matching and need no entry.
var wordBreaks = []string{" ", "-", "(", "[", "/", ":", ".", ","}

// EscapeLike makes a value literal inside LIKE ... ESCAPE '\'.
func EscapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// spaced puts a value in the form tags and file names are compared in:
// underscores and spaces are the same character in a search.
func spaced(s string) string { return strings.ReplaceAll(s, "_", " ") }

const likeEsc = ` LIKE ? ESCAPE '\'`

func filesTagged(labels, pathCol string) string {
	// Without IS NOT NULL one stray row would make NOT IN match nothing.
	return "(" + pathCol + " IN (SELECT media_path FROM media_tag_by_category WHERE media_path IS NOT NULL AND tag_label IN (" + labels + ")))"
}

// TagWordSQL matches files with a tag that has a word starting with value,
// optionally only in one category (any case).
func TagWordSQL(value, namespace, pathCol string) (string, []any) {
	labels, args := TagWordLabelsSQL(value, namespace)
	return filesTagged(labels, pathCol), args
}

// TagWordLabelsSQL selects the labels TagWordSQL looks for.
func TagWordLabelsSQL(value, namespace string) (string, []any) {
	v := EscapeLike(spaced(value))
	const label = "replace(label, '_', ' ')"
	// The plain substring test discards nearly every tag before the
	// word-start tests run.
	var b strings.Builder
	b.WriteString("SELECT label FROM tag WHERE " + label + likeEsc + " AND (" + label + likeEsc)
	args := []any{"%" + v + "%", v + "%"}
	for _, sep := range wordBreaks {
		b.WriteString(" OR " + label + likeEsc)
		args = append(args, "%"+sep+v+"%")
	}
	b.WriteString(")")
	if namespace != "" {
		b.WriteString(" AND category_label = ? COLLATE NOCASE")
		args = append(args, namespace)
	}
	return b.String(), args
}

// TagExactSQL matches files with the tag spelled value. If no tag is spelled
// exactly so, every tag that differs only in case or space/underscore counts.
func TagExactSQL(value, namespace, pathCol string) (string, []any) {
	labels, args := TagExactLabelsSQL(value, namespace)
	return filesTagged(labels, pathCol), args
}

// TagExactLabelsSQL selects the labels TagExactSQL looks for.
func TagExactLabelsSQL(value, namespace string) (string, []any) {
	ns := ""
	if namespace != "" {
		ns = " AND category_label = ? COLLATE NOCASE"
	}
	labels := "SELECT label FROM tag WHERE replace(label, '_', ' ') = ? COLLATE NOCASE" + ns +
		" AND (label = ? OR NOT EXISTS (SELECT 1 FROM tag WHERE label = ?" + ns + "))"
	args := []any{spaced(value)}
	if namespace != "" {
		args = append(args, namespace)
	}
	args = append(args, value, value)
	if namespace != "" {
		args = append(args, namespace)
	}
	return labels, args
}

// TitleSQL matches files whose name, extension included, contains value.
// Folder names don't count.
func TitleSQL(value, pathCol string) (string, []any) {
	like := "%" + EscapeLike(spaced(value)) + "%"
	path := "replace(" + pathCol + ", '_', ' ')"
	// rtrim with every character of the path except the separators strips the
	// file name, leaving the folder: SQLite has no built-in "last index of".
	// The whole-path test first keeps that work to the few paths that contain
	// the value at all.
	dir := "rtrim(" + pathCol + ", replace(replace(" + pathCol + ", '\\', ''), '/', ''))"
	return "(" + path + likeEsc + " AND substr(" + path + ", length(" + dir + ") + 1)" + likeEsc + ")",
		[]any{like, like}
}

// TermSQL is a plain search term: a word start in any tag, or anywhere in the
// file name.
func TermSQL(value, pathCol string) (string, []any) {
	tag, args := TagWordSQL(value, "", pathCol)
	title, titleArgs := TitleSQL(value, pathCol)
	return "(" + tag + " OR " + title + ")", append(args, titleArgs...)
}

// linePredicate is the part of the library query's predicate a job needs.
type linePredicate struct {
	Type       string `json:"type"`
	Value      string `json:"value"`
	Exclude    bool   `json:"exclude"`
	Any        bool   `json:"any"`
	Namespace  string `json:"namespace"`
	Unresolved bool   `json:"unresolved"`
}

// lineConditionSQL compiles the job query condition line:"<data>", where data
// is the search line's predicates as base64url JSON, against media m. Encoding
// the predicates instead of spelling them in the job language keeps a quote,
// wildcard or backslash in a tag from changing which files a job runs on.
//
// Anything it can't read matches nothing: jobs act on what this selects.
func lineConditionSQL(data string) (string, []any) {
	const nothing = "1=0"
	raw, err := base64.RawURLEncoding.DecodeString(data)
	if err != nil {
		return nothing, nil
	}
	var preds []linePredicate
	if err := json.Unmarshal(raw, &preds); err != nil || len(preds) == 0 {
		return nothing, nil
	}
	var conjuncts, anyOf []string
	var args, anyArgs []any
	for _, p := range preds {
		clause, cArgs := lineClauseSQL(p)
		if clause == "" {
			return nothing, nil
		}
		switch {
		case p.Exclude:
			conjuncts = append(conjuncts, "NOT COALESCE("+clause+", 0)")
			args = append(args, cArgs...)
		case p.Any:
			anyOf = append(anyOf, clause)
			anyArgs = append(anyArgs, cArgs...)
		default:
			conjuncts = append(conjuncts, clause)
			args = append(args, cArgs...)
		}
	}
	if len(anyOf) > 0 {
		conjuncts = append(conjuncts, "("+strings.Join(anyOf, " OR ")+")")
		args = append(args, anyArgs...)
	}
	return "(" + strings.Join(conjuncts, " AND ") + ")", args
}

// lineClauseSQL is the include form of one predicate, "" if it has none here.
func lineClauseSQL(p linePredicate) (string, []any) {
	if p.Value == "" {
		return "", nil
	}
	switch p.Type {
	case "term":
		return TermSQL(p.Value, "m.path")
	case "tagword":
		return TagWordSQL(p.Value, p.Namespace, "m.path")
	case "title":
		return TitleSQL(p.Value, "m.path")
	case "tag":
		if p.Namespace != "" || p.Unresolved {
			return TagExactSQL(p.Value, p.Namespace, "m.path")
		}
	case "path", "description", "hash":
		return "COALESCE(m." + p.Type + likeEsc + ", 0)", []any{"%" + EscapeLike(p.Value) + "%"}
	case "category", "orientation", "faces", "dupe":
	default:
		return "", nil
	}
	return (&ConditionNode{Column: p.Type, Operator: "=", Value: p.Value}).ToSQL()
}
