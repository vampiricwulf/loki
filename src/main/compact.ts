// Compact libraries: files and tags are numbers, and media_tag_by_category is a
// view (media-server/media/compact.go, which also makes them). What a view
// can't do: no ON CONFLICT clause, no rowid, and changes is always 0.
import fs from 'fs';
import type { Database } from './database';
// Shared with the server: media-server/media/compact.go says how it works.
import rewrites from '../../media-server/media/compact-sql.json';

const REWRITES = rewrites.map(
  ([from, to]) => [new RegExp(from, 'g'), to] as const
);

// The newest layout this version knows.
const COMPACT_VERSION = 1;

export class NewerLibraryError extends Error {
  constructor() {
    super(
      'This library was made by a newer version. Update this program first.'
    );
  }
}

/** Refuses a library whose layout this version doesn't know. */
export async function checkLibraryVersion(
  db: Pick<Database, 'get'>
): Promise<void> {
  const row = await db.get('PRAGMA user_version');
  if ((row?.user_version ?? 0) > COMPACT_VERSION) throw new NewerLibraryError();
}

/**
 * The server converts a library under another name and then renames it. After a
 * power cut in between there is no library, and opening it would make an empty
 * one. Mirrors FinishSwitch in media-server/media/convert.go.
 */
export function finishSwitch(library: string): void {
  const before = `${library}.before-compact`;
  const converted = `${library}.compact`;
  if (fs.existsSync(library) || !fs.existsSync(before)) return;
  fs.renameSync(fs.existsSync(converted) ? converted : before, library);
}

// The layout can't change while a library is open, and asking each time would put
// every search behind whatever the shared connection is busy with.
const layouts = new WeakMap<object, Promise<boolean>>();

/** Whether the library has the compact layout. */
export function isCompact(db: Pick<Database, 'get'>): Promise<boolean> {
  let compact = layouts.get(db);
  if (!compact) {
    compact = db
      .get('PRAGMA user_version')
      .then((row) => (row?.user_version ?? 0) >= COMPACT_VERSION);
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
