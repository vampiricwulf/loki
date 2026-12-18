// src/main/line-sql.ts
// Clauses behind the search line. Mirror of media-server/media/linesearch.go,
// where the reasoning lives; both are held to the statements recorded in
// media-server/testdata/line-search-sql.json.

const WORD_BREAKS = [' ', '-', '(', '[', '/', ':', '.', ','];
const LIKE_ESC = " LIKE ? ESCAPE '\\'";

/** Make a value literal inside LIKE ... ESCAPE '\'. */
export function escapeLike(s: string): string {
  return s.replace(/[\\%_]/g, (c) => `\\${c}`);
}

// Underscores and spaces are the same character in a search.
const spaced = (s: string) => s.replace(/_/g, ' ');

const filesTagged = (labels: string) =>
  '(media.path IN (SELECT media_path FROM media_tag_by_category ' +
  `WHERE media_path IS NOT NULL AND tag_label IN (${labels})))`;

/** A tag with a word starting with value, optionally in one category. */
export function tagWordSQL(
  value: string,
  namespace: string | undefined,
  params: string[]
): string {
  const v = escapeLike(spaced(value));
  const label = "replace(label, '_', ' ')";
  params.push(`%${v}%`, `${v}%`, ...WORD_BREAKS.map((sep) => `%${sep}${v}%`));
  let labels =
    `SELECT label FROM tag WHERE ${label}${LIKE_ESC} AND (${label}${LIKE_ESC}` +
    `${WORD_BREAKS.map(() => ` OR ${label}${LIKE_ESC}`).join('')})`;
  if (namespace) {
    labels += ' AND category_label = ? COLLATE NOCASE';
    params.push(namespace);
  }
  return filesTagged(labels);
}

/** The tag spelled value, else every tag differing only in case or spacing. */
export function tagExactSQL(
  value: string,
  namespace: string | undefined,
  params: string[]
): string {
  const ns = namespace ? ' AND category_label = ? COLLATE NOCASE' : '';
  const nsParam = namespace ? [namespace] : [];
  params.push(spaced(value), ...nsParam, value, value, ...nsParam);
  return filesTagged(
    "SELECT label FROM tag WHERE replace(label, '_', ' ') = ? COLLATE NOCASE" +
      `${ns} AND (label = ? OR NOT EXISTS (SELECT 1 FROM tag WHERE label = ?${ns}))`
  );
}

/** A file name, extension included but not its folders, containing value. */
export function titleSQL(value: string, params: string[]): string {
  const like = `%${escapeLike(spaced(value))}%`;
  params.push(like, like);
  const path = "replace(media.path, '_', ' ')";
  const dir =
    "rtrim(media.path, replace(replace(media.path, '\\', ''), '/', ''))";
  return `(${path}${LIKE_ESC} AND substr(${path}, length(${dir}) + 1)${LIKE_ESC})`;
}

/** A plain term: a word start in any tag, or anywhere in the file name. */
export function termSQL(value: string, params: string[]): string {
  return `(${tagWordSQL(value, undefined, params)} OR ${titleSQL(value, params)})`;
}
