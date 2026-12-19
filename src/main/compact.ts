// Compact libraries: files and tags are numbers, and media_tag_by_category is a
// view (media-server/media/compact.go, which also makes them). What a view
// can't do: no ON CONFLICT clause, no rowid, and changes is always 0.
import type { Database } from './database';
// Shared with the server: media-server/media/compact.go says how it works.
import rewrites from '../../media-server/media/compact-sql.json';

const REWRITES = rewrites.map(
  ([from, to]) => [new RegExp(from, 'g'), to] as const
);

// The layout can't change while a library is open, and asking each time would put
// every search behind whatever the shared connection is busy with.
const layouts = new WeakMap<object, Promise<boolean>>();

/** Whether the library has the compact layout. */
export function isCompact(db: Pick<Database, 'get'>): Promise<boolean> {
  let compact = layouts.get(db);
  if (!compact) {
    compact = db
      .get('PRAGMA user_version')
      .then((row) => (row?.user_version ?? 0) >= 1);
    layouts.set(db, compact);
    compact.catch(() => layouts.delete(db));
  }
  return compact;
}

/** A library search or count, as the library's layout wants it. */
export async function searchSQL(
  db: Pick<Database, 'get'>,
  sql: string
): Promise<string> {
  if (!(await isCompact(db))) return sql;
  return REWRITES.reduce(
    (query, [from, to]) => query.replace(from, to),
    sql.replace(/\s+/g, ' ')
  );
}
