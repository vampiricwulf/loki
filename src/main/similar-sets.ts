import type { Database } from './database';

type Connection = Pick<Database, 'get'>;

// Each set's files, best first, as one JSON text. SQLite writes it on its own
// thread; handing over hundreds of thousands of rows would hold up this one.
// The ranking is media-server/media/similar_sets.go's. The app ships SQLite
// 3.41, which has no ORDER BY inside an aggregate: the window's running list
// is whole at the set's last file.
const SETS_SQL = `SELECT json_group_array(json(paths)) AS sets FROM (
  SELECT json_group_array(path) OVER (PARTITION BY set_id ORDER BY place) AS paths,
    place, files
  FROM (
    SELECT s.set_id, s.media_path AS path,
      ROW_NUMBER() OVER ranked AS place,
      COUNT(*) OVER (PARTITION BY s.set_id) AS files
    FROM similar_member s JOIN media m ON m.path = s.media_path
    WINDOW ranked AS (PARTITION BY s.set_id ORDER BY
      COALESCE(m.width, 0) * COALESCE(m.height, 0) DESC,
      COALESCE(m.size, 0) DESC, LENGTH(s.media_path), s.media_path)
  )
) WHERE place = files AND files > 1`;

/**
 * The sets of near-identical images the media server's group-similar job
 * stored, or none: the job may never have run, and the tables may be missing.
 * `sets` is JSON text.
 */
export const loadSimilarSets = (db: Connection) => async () => {
  const none = { runAt: 0, threshold: 0, sets: '[]' };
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
  };
};
