import type { Database } from './database';

type Connection = Pick<Database, 'get'>;

// How much of a picture its tags say is covered: 0 for nothing, 1 for parts hidden
// by the scene itself (steam, hair), 2 for parts covered over. The tagger gives
// some files both "censored" and "uncensored"; those count as 1. A file without
// any of these tags counts as 0, so one not tagged yet is ranked by its size.
const CENSOR_LEVEL_SQL = `SELECT media_path, CASE
    WHEN MAX(kind = 'none') THEN MIN(MAX(kind <> 'none'), 1)
    WHEN MAX(kind = 'covered') THEN 2
    WHEN MAX(kind = 'scene') THEN 1
    ELSE 2 END AS level
  FROM (SELECT media_path, CASE
    WHEN tag_label = 'uncensored' THEN 'none'
    WHEN tag_label = 'censored' THEN 'unsaid'
    WHEN tag_label IN ('convenient censoring', 'out-of-frame censoring',
      'hair censor', 'tail censor', 'steam censor', 'soap censor',
      'light censor', 'pointless censoring', 'transparent censoring') THEN 'scene'
    ELSE 'covered' END AS kind
    FROM media_tag_by_category WHERE tag_label IN ('uncensored', 'censored',
      'convenient censoring', 'out-of-frame censoring',
      'hair censor', 'tail censor', 'steam censor', 'soap censor',
      'light censor', 'pointless censoring', 'transparent censoring',
      'bar censor', 'mosaic censoring', 'blur censor',
      'blank censor', 'heart censor', 'novelty censor', 'character censor',
      'identity censor', 'censored nipples'))
  GROUP BY media_path`;

// Each set's files, best first, as one JSON text. SQLite writes it on its own
// thread; handing over hundreds of thousands of rows would hold up this one.
// The ranking is media-server/media/similar_sets.go's. The app ships SQLite
// 3.41, which has no ORDER BY inside an aggregate: the window's running list
// is whole at the set's last file.
// `copies` goes with `sets`: the place in the set of the first file with the
// same hash and size, and the same hash of the whole file where the server
// read it to the end (`whole`: the column of its `content` table, or '' for a
// library from before that). A file that was never hashed is like no other.
// `matches` is the same for the first file with the same look, as the job
// numbered it, and the same censor level; a look of 0 is like no other.
// `look` is the column, or 0 for a table from before the job recorded it.
// `censored` is each file's censor level, for a viewer that leaves the more
// censored files out of what it plays.
const setsSQL = (
  look: string,
  content: boolean
) => `SELECT json_group_array(json(paths)) AS sets,
  json_group_array(json(firsts)) AS copies,
  json_group_array(json(likes)) AS matches,
  json_group_array(json(levels)) AS censored
FROM (
  SELECT json_group_array(path) OVER running AS paths,
    json_group_array(first - 1) OVER running AS firsts,
    json_group_array(first_like - 1) OVER running AS likes,
    json_group_array(level) OVER running AS levels,
    place, files
  FROM (SELECT set_id, path, place, files, level,
    CASE WHEN hash <> '' AND size > 0
      THEN MIN(place) OVER (PARTITION BY set_id, hash, size, whole) ELSE place END AS first,
    CASE WHEN look <> 0
      THEN MIN(place) OVER (PARTITION BY set_id, look, level) ELSE place END AS first_like
  FROM (
    SELECT s.set_id, s.media_path AS path, m.hash, m.size,
      ${content ? "COALESCE(ct.whole, '')" : "''"} AS whole,
      ${look} AS look, COALESCE(c.level, 0) AS level,
      ROW_NUMBER() OVER ranked AS place,
      COUNT(*) OVER (PARTITION BY s.set_id) AS files
    FROM similar_member s JOIN media m ON m.path = s.media_path
    ${content ? 'LEFT JOIN content ct ON ct.id = m.content_id' : ''}
    LEFT JOIN (${CENSOR_LEVEL_SQL}) c ON c.media_path = s.media_path
    WINDOW ranked AS (PARTITION BY s.set_id ORDER BY
      COALESCE(c.level, 0),
      COALESCE(m.width, 0) * COALESCE(m.height, 0) DESC,
      COALESCE(m.size, 0) DESC, LENGTH(s.media_path), s.media_path)
  ))
  WINDOW running AS (PARTITION BY set_id ORDER BY place)
) WHERE place = files AND files > 1`;

// The files that look like one outside their set, as one JSON text: their
// paths, the numbers the job gave them, each one's place among them in the
// order of a set (lower is better), the numbers of the files each looks
// like, and each one's censor level. media-server/media/similar_sets.go's SimilarNear says what it is for.
// A file in no set has a row with a set of its own, which the query above
// drops as a set of one.
const NEAR_SQL = `SELECT json_object('paths', json_group_array(path),
  'ids', json_group_array(id), 'ranks', json_group_array(place),
  'lists', json_group_array(json(near)),
  'censored', json_group_array(level)) AS near
FROM (SELECT s.media_path AS path, s.near_id AS id,
    COALESCE(c.level, 0) AS level,
    CASE WHEN json_valid(s.near) THEN s.near ELSE '[]' END AS near,
    ROW_NUMBER() OVER (ORDER BY COALESCE(c.level, 0),
      COALESCE(m.width, 0) * COALESCE(m.height, 0) DESC,
      COALESCE(m.size, 0) DESC, LENGTH(s.media_path), s.media_path) AS place
  FROM similar_member s JOIN media m ON m.path = s.media_path
  LEFT JOIN (${CENSOR_LEVEL_SQL}) c ON c.media_path = s.media_path
  WHERE s.near_id > 0)`;

const NO_NEAR = '{"paths":[],"ids":[],"ranks":[],"lists":[],"censored":[]}';

/** NEAR_SQL's answer, or none for a table from before the job recorded it. */
const loadNear = async (db: Connection): Promise<string> => {
  const columns = await db.get(
    `SELECT COUNT(*) AS n FROM pragma_table_info('similar_member')
     WHERE name IN ('near_id', 'near')`
  );
  if (columns?.n !== 2) return NO_NEAR;
  return (await db.get(NEAR_SQL))?.near ?? NO_NEAR;
};

/**
 * The sets of near-identical images the media server's group-similar job
 * stored, or none: the job may never have run, and the tables may be missing.
 * `sets`, `copies`, `matches`, `censored` and `near` are JSON text.
 */
export const loadSimilarSets = (db: Connection) => async () => {
  const none = {
    runAt: 0,
    threshold: 0,
    sets: '[]',
    copies: '[]',
    matches: '[]',
    censored: '[]',
    near: NO_NEAR,
  };
  const tables = await db.get(
    `SELECT COUNT(*) AS n FROM sqlite_master
     WHERE type = 'table' AND name IN ('similar_member', 'similar_state')`
  );
  if (tables?.n !== 2) return none;
  const state = await db.get(
    'SELECT run_at AS runAt, threshold FROM similar_state'
  );
  if (!state) return none;
  const look = await db.get(
    `SELECT COUNT(*) AS n FROM pragma_table_info('similar_member') WHERE name = 'look'`
  );
  const content = await db.get(
    `SELECT (SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'content')
      + (SELECT COUNT(*) FROM pragma_table_info('media') WHERE name = 'content_id') AS n`
  );
  const row = await db.get(setsSQL(look?.n ? 's.look' : '0', content?.n === 2));
  return {
    runAt: state.runAt,
    threshold: state.threshold,
    sets: row?.sets ?? '[]',
    copies: row?.copies ?? '[]',
    matches: row?.matches ?? '[]',
    censored: row?.censored ?? '[]',
    near: await loadNear(db),
  };
};
