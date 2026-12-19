// Compact libraries: files and tags are numbers, and media_tag_by_category is a
// view (media-server/media/compact.go, which also makes them). What a view
// can't do: no ON CONFLICT clause, no rowid, and changes is always 0.
import type { Database } from './database';

/** Whether the library has the compact layout. */
export async function isCompact(db: Pick<Database, 'get'>): Promise<boolean> {
  const row = await db.get('PRAGMA user_version');
  return (row?.user_version ?? 0) >= 1;
}
