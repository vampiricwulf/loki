// src/main/query-sql.ts
import type { Predicate } from '../renderer/query/types';
import {
  escapeLike,
  tagExactSQL,
  tagWordSQL,
  termSQL,
  titleSQL,
} from './line-sql';

export type FilteringMode = 'AND' | 'OR' | 'EXCLUSIVE' | 'LINE';

// Columns returned for the library list. NOTE: `media.description` is
// intentionally NOT selected — it's a large text column the list view doesn't
// use (the detail/metadata view fetches it on demand). It is still available
// as a WHERE filter (see clauseFor 'description'). Ordering is done in the
// renderer, so queries emit no ORDER BY.
const BASE_COLUMNS = 'media.path, media.elo, media.height, media.width';

// Tag columns are NULL for category-driven / no-tag queries (a category spans
// many tags, so there's no single per-tag weight/timestamp to surface).
// battles and file modification time ride at the end (battle-mode pairing needs per-item match counts);
// every consumer of these column lists joins `media`.
const NULL_TAG_COLS =
  'NULL AS weight, NULL AS tag_label, NULL AS time_stamp, ' +
  'COALESCE(media.mtime, 0) AS created_at, media.battles AS battles, COALESCE(media.mtime, 0) AS modified_ms';

// The expression every media-item query emits into the created_at slot, which
// becomes the item's mtimeMs (the date sort key): the file's recorded
// modification time, falling back for rows without one to when the matched
// tag was applied, else 0. Tag rows carry created_at in Unix seconds when the
// media server wrote them and in ms when this app did, so the fallback is
// brought to ms (anything under 1e11 can only be seconds). Mirrors mtimeMsSQL
// in media-server/media_query.go.
export function mtimeMsSQL(mediaAlias: string, createdAt: string): string {
  return (
    `COALESCE(${mediaAlias}.mtime, CASE WHEN ${createdAt} < 100000000000 ` +
    `THEN ${createdAt} * 1000 ELSE ${createdAt} END, 0)`
  );
}

// Columns when the query is DRIVEN from media_tag_by_category (mtcw), surfacing
// the per-assignment weight/tag/timestamp.
const DRIVEN_TAG_COLUMNS =
  'mtcw.media_path AS path, media.elo AS elo, media.height AS height, ' +
  'media.width AS width, mtcw.weight AS weight, mtcw.tag_label AS tag_label, ' +
  `mtcw.time_stamp AS time_stamp, ${mtimeMsSQL('media', 'mtcw.created_at')} AS created_at, ` +
  'media.battles AS battles, COALESCE(media.mtime, 0) AS modified_ms';

function clauseFor(p: Predicate, params: string[]): string {
  const like = `%${p.value}%`;
  switch (p.type) {
    case 'term':
    case 'tagword':
    case 'title': {
      let clause: string;
      if (p.type === 'term') clause = termSQL(p.value, params);
      else if (p.type === 'tagword')
        clause = tagWordSQL(p.value, p.namespace, params);
      else clause = titleSQL(p.value, params);
      return p.exclude ? `(NOT ${clause})` : clause;
    }
    case 'tag':
      if (p.namespace || p.unresolved) {
        const clause = tagExactSQL(p.value, p.namespace, params);
        return p.exclude ? `(NOT ${clause})` : clause;
      }
      params.push(p.value);
      return p.exclude
        ? '(NOT EXISTS (SELECT 1 FROM media_tag_by_category mtc WHERE mtc.media_path = media.path AND mtc.tag_label = ?))'
        : '(EXISTS (SELECT 1 FROM media_tag_by_category mtc WHERE mtc.media_path = media.path AND mtc.tag_label = ?))';
    case 'category':
      params.push(p.value);
      return p.exclude
        ? '(NOT EXISTS (SELECT 1 FROM media_tag_by_category mtc WHERE mtc.media_path = media.path AND mtc.category_label = ?))'
        : '(EXISTS (SELECT 1 FROM media_tag_by_category mtc WHERE mtc.media_path = media.path AND mtc.category_label = ?))';
    case 'path':
      params.push(like);
      return p.exclude ? '(media.path NOT LIKE ?)' : '(media.path LIKE ?)';
    case 'description':
      params.push(like);
      return p.exclude ? '(media.description NOT LIKE ?)' : '(media.description LIKE ?)';
    case 'hash':
      params.push(like);
      return p.exclude ? '(media.hash NOT LIKE ?)' : '(media.hash LIKE ?)';
    case 'faces': {
      // faces:ungrouped — media whose detected faces are ALL still unassigned
      // (the People panel's Ungrouped card). One grouped face disqualifies
      // the item: it already carries a person tag, and secondary detections
      // (background faces, dupes) used to drag fully-tagged media into this
      // view. The face table is created by the media server in the shared
      // library DB; the predicate is only offered from the People panel
      // (which requires the server), so the table existing here is a safe
      // assumption. Unknown values match nothing.
      if (p.value === 'ungrouped') {
        const ungroupedOnly =
          '(EXISTS (SELECT 1 FROM face f WHERE f.media_path = media.path AND COALESCE(f.person_id, 0) = 0)' +
          ' AND NOT EXISTS (SELECT 1 FROM face g WHERE g.media_path = media.path AND COALESCE(g.person_id, 0) <> 0))';
        return p.exclude ? `(NOT ${ungroupedOnly})` : ungroupedOnly;
      }
      return p.exclude ? '(1=1)' : '(1=0)';
    }
    case 'dupe': {
      // dupe:<group id> — the active members of one duplicate-candidate
      // group; dupe:pending — every item still waiting on review; dupe:any —
      // every grouped item. Mirror of media_query.go / media.DuplicatePredicateSQL.
      // Like `faces`, the tables are created by the media server in the shared
      // library DB and the predicate is only offered from the Duplicates
      // panel (which requires the server). Unknown values match nothing.
      const v = p.value.trim().toLowerCase();
      let clause: string | null = null;
      if (v === 'pending') {
        clause =
          '(EXISTS (SELECT 1 FROM duplicate_member dm JOIN duplicate_group dg ON dg.id = dm.group_id' +
          " WHERE dm.media_path = media.path AND dm.excluded = 0 AND dg.status = 'pending'))";
      } else if (v === 'any' || v === 'all') {
        clause =
          '(EXISTS (SELECT 1 FROM duplicate_member dm WHERE dm.media_path = media.path))';
      } else if (/^[1-9]\d*$/.test(v)) {
        params.push(v);
        clause =
          '(EXISTS (SELECT 1 FROM duplicate_member dm WHERE dm.media_path = media.path' +
          ' AND dm.group_id = ? AND dm.excluded = 0))';
      }
      if (clause === null) return p.exclude ? '(1=1)' : '(1=0)';
      return p.exclude ? `(NOT ${clause})` : clause;
    }
    case 'orientation': {
      // orientation:landscape / portrait / square — compares the stored media
      // dimensions. Items with missing or zero width/height have no known
      // orientation: they never match an include, and an exclude keeps them
      // (excluding "landscape" should not hide unscanned items). Unknown
      // values match nothing. Mirror of media_query.go.
      const cmp = { landscape: '>', portrait: '<', square: '=' }[
        p.value.toLowerCase()
      ];
      if (!cmp) return p.exclude ? '(1=1)' : '(1=0)';
      const oriented = `(media.width > 0 AND media.height > 0 AND media.width ${cmp} media.height)`;
      return p.exclude ? `(NOT ${oriented})` : oriented;
    }
    case 'similar':
    case 'visual':
    case 'clip':
    case 'face':
      // Similarity search requires the embedding backend, which only exists in
      // the media-server (web mode). In Electron's local-SQLite path we cannot
      // resolve it, so treat it as no constraint and warn. The server path
      // (/api/media/query) handles these properly.
      console.warn(
        `Visual search ('${p.type}:') is only available in server/web mode; ignoring this predicate in local mode.`
      );
      return '(1=1)';
    default: {
      const _never: never = p.type as never;
      throw new Error(`Unknown predicate type: ${_never}`);
    }
  }
}

// AND-join clauses for the conjunct "rest" of an intersection fast path.
function andJoin(preds: Predicate[], params: string[]): string {
  return preds.map((p) => clauseFor(p, params)).join(' AND ');
}

// General, always-correct path: scan `media` and combine the predicate clauses
// LEFT-TO-RIGHT using the given connectors (connectors[i] joins valid[i+1] to
// the running expression), parenthesized so evaluation is left-associative and
// matches how the chips read. Surfaces tag columns via a LEFT JOIN on the first
// include-tag (if any). Used for mixed AND/OR and exclude/non-tag-only queries.
function mediaScan(
  valid: Predicate[],
  connectors: ('AND' | 'OR')[]
): { sql: string; params: string[] } {
  const primaryTag = valid.find(isIncludeTag)?.value;
  const params: string[] = [];
  let select: string;
  if (primaryTag) {
    select =
      `SELECT ${BASE_COLUMNS}, mtcw.weight AS weight, mtcw.tag_label AS tag_label, ` +
      `mtcw.time_stamp AS time_stamp, ${mtimeMsSQL('media', 'mtcw.created_at')} AS created_at, ` +
      `media.battles AS battles, COALESCE(media.mtime, 0) AS modified_ms ` +
      `FROM media LEFT JOIN media_tag_by_category mtcw ` +
      `ON mtcw.media_path = media.path AND mtcw.tag_label = ?`;
    params.push(primaryTag); // JOIN param comes first in the SQL
  } else {
    select = `SELECT ${BASE_COLUMNS}, ${NULL_TAG_COLS} FROM media`;
  }
  let expr = clauseFor(valid[0], params);
  for (let i = 1; i < valid.length; i += 1) {
    expr = `(${expr} ${connectors[i - 1]} ${clauseFor(valid[i], params)})`;
  }
  return { sql: `${select} WHERE ${expr}`, params };
}

// A predicate that names one label, so it can drive a query from the tag index
// and supply its weight and timestamp columns.
const isIncludeTag = (p: Predicate) =>
  p.type === 'tag' && !p.exclude && !p.namespace && !p.unresolved;
const isIncludeCat = (p: Predicate) => p.type === 'category' && !p.exclude;

// clauseFor with the search line's reading of the text filters: the value is
// literal (no % or _ wildcards), and excluding one keeps the items that have no
// such text, or for orientation no known size, at all.
function lineClause(p: Predicate, params: string[]): string {
  if (p.type === 'path' || p.type === 'description' || p.type === 'hash') {
    params.push(`%${escapeLike(p.value)}%`);
    const clause = `COALESCE(media.${p.type} LIKE ? ESCAPE '\\', 0)`;
    return p.exclude ? `(NOT ${clause})` : `(${clause})`;
  }
  if (p.type === 'orientation' && p.exclude)
    return `(NOT COALESCE(${clauseFor({ ...p, exclude: false }, params)}, 0))`;
  return clauseFor(p, params);
}

// The predicates of a search line: every plain one, none of the excluded ones,
// and at least one of those marked `any`. Order and join don't matter. Mirror
// of buildLineQuery in media-server/media_query.go.
function buildLineQuery(valid: Predicate[]): { sql: string; params: string[] } {
  const anyOf = valid.filter((p) => p.any && !p.exclude);
  const rest = valid.filter((p) => !p.any || p.exclude);
  if (rest.length === 0 && anyOf.every(isIncludeTag)) {
    // "Any of these exact tags" is the union search.
    const union = buildMediaQuery(
      anyOf.map((p) => ({ type: 'tag', value: p.value, exclude: false, join: 'OR' })),
      'OR'
    );
    // One row per file, not one per tag it carries.
    if (anyOf.length > 1) union.sql += ' GROUP BY mtcw.media_path';
    return union;
  }

  const params: string[] = [];
  const conjuncts: string[] = [];
  let sql = `SELECT ${BASE_COLUMNS}, ${NULL_TAG_COLS} FROM media`;
  const driver = rest.find(isIncludeTag) ?? rest.find(isIncludeCat);
  if (driver) params.push(driver.value);
  if (driver?.type === 'tag') {
    sql =
      `SELECT ${DRIVEN_TAG_COLUMNS} FROM media_tag_by_category mtcw ` +
      `LEFT JOIN media ON media.path = mtcw.media_path`;
    conjuncts.push('mtcw.tag_label = ?');
  } else if (driver) {
    sql =
      `SELECT ${BASE_COLUMNS}, ${NULL_TAG_COLS} ` +
      `FROM (SELECT DISTINCT media_path FROM media_tag_by_category ` +
      `WHERE category_label = ?) cat JOIN media ON media.path = cat.media_path`;
  }
  rest
    .filter((p) => p !== driver)
    .forEach((p) => conjuncts.push(lineClause(p, params)));
  if (anyOf.length > 0) {
    const alts = anyOf.map((p) => {
      if (!isIncludeTag(p)) return lineClause(p, params);
      // As a set rather than a lookup per file: nothing narrows the scan
      // before this group runs.
      params.push(p.value);
      return '(media.path IN (SELECT media_path FROM media_tag_by_category WHERE tag_label = ?))';
    });
    conjuncts.push(`(${alts.join(' OR ')})`);
  }
  if (conjuncts.length > 0) sql += ` WHERE ${conjuncts.join(' AND ')}`;
  return { sql, params };
}

export function buildMediaQuery(
  predicates: Predicate[],
  mode: FilteringMode
): { sql: string; params: string[] } {
  const valid = (predicates || []).filter((p) => p && p.value);

  if (valid.length === 0) {
    return {
      sql: `SELECT ${BASE_COLUMNS}, ${NULL_TAG_COLS} FROM media`,
      params: [],
    };
  }

  if (mode === 'LINE') return buildLineQuery(valid);

  const defaultJoin: 'AND' | 'OR' = mode === 'OR' ? 'OR' : 'AND';
  const joinOf = (p: Predicate): 'AND' | 'OR' => p.join ?? defaultJoin;

  // Predicates combine LEFT-TO-RIGHT: the first predicate is the base and each
  // subsequent predicate's join is the operator connecting it to the running
  // result (its chip badge; the first chip's badge is hidden). So [a, b(OR)]
  // reads "a OR b" (union) and [a, b(AND)] reads "a AND b" (intersection).
  // Homogeneous all-AND / all-OR get index-driven fast paths; mixed operators
  // fall back to a correct left-to-right media scan.
  const connectors = valid.slice(1).map(joinOf);
  const allOr = connectors.length > 0 && connectors.every((c) => c === 'OR');
  const allAnd = connectors.every((c) => c === 'AND'); // also true for one predicate

  // ---- Union (all-OR): "media with ANY of these" via an indexed IN lookup ----
  if (allOr && valid.every(isIncludeTag)) {
    const params = valid.map((p) => p.value);
    const ph = valid.map(() => '?').join(', ');
    return {
      sql:
        `SELECT ${DRIVEN_TAG_COLUMNS} FROM media_tag_by_category mtcw ` +
        `LEFT JOIN media ON media.path = mtcw.media_path ` +
        `WHERE mtcw.tag_label IN (${ph})`,
      params,
    };
  }
  if (allOr && valid.every(isIncludeCat)) {
    const params = valid.map((p) => p.value);
    const ph = valid.map(() => '?').join(', ');
    return {
      sql:
        `SELECT ${BASE_COLUMNS}, ${NULL_TAG_COLS} ` +
        `FROM (SELECT DISTINCT media_path FROM media_tag_by_category ` +
        `WHERE category_label IN (${ph})) cat ` +
        `JOIN media ON media.path = cat.media_path`,
      params,
    };
  }

  // ---- Intersection (single predicate or all-AND): drive from an indexed
  //      tag/category, with the rest as AND conjuncts ----
  if (allAnd) {
    const driveTag = valid.find(isIncludeTag);
    if (driveTag) {
      const params: string[] = [driveTag.value]; // driving join param first
      const rest = valid.filter((p) => p !== driveTag);
      const restWhere = andJoin(rest, params);
      const extra = restWhere ? ` AND ${restWhere}` : '';
      return {
        sql:
          `SELECT ${DRIVEN_TAG_COLUMNS} FROM media_tag_by_category mtcw ` +
          `LEFT JOIN media ON media.path = mtcw.media_path ` +
          `WHERE mtcw.tag_label = ?${extra}`,
        params,
      };
    }
    const driveCat = valid.find(isIncludeCat);
    if (driveCat) {
      const params: string[] = [driveCat.value];
      const rest = valid.filter((p) => p !== driveCat);
      const restWhere = andJoin(rest, params);
      const where = restWhere ? ` WHERE ${restWhere}` : '';
      return {
        sql:
          `SELECT ${BASE_COLUMNS}, ${NULL_TAG_COLS} ` +
          `FROM (SELECT DISTINCT media_path FROM media_tag_by_category ` +
          `WHERE category_label = ?) cat ` +
          `JOIN media ON media.path = cat.media_path${where}`,
        params,
      };
    }
    // No drivable tag/category (paths/hash/excludes only) → AND media scan.
    return mediaScan(valid, connectors);
  }

  // ---- Mixed AND/OR operators → correct left-to-right media scan ----
  return mediaScan(valid, connectors);
}
