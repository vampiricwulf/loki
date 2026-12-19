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
// same hash and size. A file that was never hashed is like no other.
const SETS_SQL = `SELECT json_group_array(json(paths)) AS sets,
  json_group_array(json(firsts)) AS copies
FROM (
  SELECT json_group_array(path) OVER running AS paths,
    json_group_array(first - 1) OVER running AS firsts,
    place, files
  FROM (SELECT set_id, path, place, files,
    CASE WHEN hash <> '' AND size > 0
      THEN MIN(place) OVER (PARTITION BY set_id, hash, size) ELSE place END AS first
  FROM (
    SELECT s.set_id, s.media_path AS path, m.hash, m.size,
      ROW_NUMBER() OVER ranked AS place,
      COUNT(*) OVER (PARTITION BY s.set_id) AS files
    FROM similar_member s JOIN media m ON m.path = s.media_path
    LEFT JOIN (${CENSOR_LEVEL_SQL}) c ON c.media_path = s.media_path
    WINDOW ranked AS (PARTITION BY s.set_id ORDER BY
      COALESCE(c.level, 0),
      COALESCE(m.width, 0) * COALESCE(m.height, 0) DESC,
      COALESCE(m.size, 0) DESC, LENGTH(s.media_path), s.media_path)
  ))
  WINDOW running AS (PARTITION BY set_id ORDER BY place)
) WHERE place = files AND files > 1`;

/**
 * The sets of near-identical images the media server's group-similar job
 * stored, or none: the job may never have run, and the tables may be missing.
 * `sets` and `copies` are JSON text.
 */
export const loadSimilarSets = (db: Connection) => async () => {
  const none = { runAt: 0, threshold: 0, sets: '[]', copies: '[]' };
  const tables = await db.get(
    `SELECT COUNT(*) AS n FROM sqlite_master
     WHERE type = 'table' AND name IN ('similar_member', 'similar_state')`
  );
  if (tables?.n !== 2) return none;
  const state = await db.get(
    'SELECT run_at AS runAt, threshold FROM similar_state'
  );
  if (!state) return none;
  const row = await db.get(SETS_SQL);
  return {
    runAt: state.runAt,
    threshold: state.threshold,
    sets: row?.sets ?? '[]',
    copies: row?.copies ?? '[]',
  };
};
