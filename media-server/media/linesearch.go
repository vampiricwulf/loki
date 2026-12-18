package media

import "strings"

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
	return filesTagged(b.String(), pathCol), args
}

// TagExactSQL matches files with the tag spelled value. If no tag is spelled
// exactly so, every tag that differs only in case or space/underscore counts.
func TagExactSQL(value, namespace, pathCol string) (string, []any) {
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
	return filesTagged(labels, pathCol), args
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
