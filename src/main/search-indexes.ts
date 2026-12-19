// Indexes holding every column a library search reads, so a search never
// visits the rows. Mirror of media-server/media/search_indexes.go, where the
// reasoning lives.
import type { Database } from './database';
import { isCompact } from './compact';

type Connection = Pick<Database, 'get' | 'run'>;

const MEDIA_INDEX =
  'CREATE INDEX IF NOT EXISTS idx_media_list ON media(path, elo, height, width, mtime, battles)';

const SEARCH_INDEXES = [
  MEDIA_INDEX,
  'CREATE INDEX IF NOT EXISTS idx_mtbc_tag_files ON media_tag_by_category(tag_label, media_path, weight, time_stamp, created_at)',
];

// Repeat the first column of another index; earlier versions created them.
const REDUNDANT_INDEXES = [
  'idx_mtc_tag_label',
  'idx_mtbc_tag_label',
  'idx_mtc_media_path',
  'idx_mtbc_media_path',
  'idx_media_path',
];

// The most tag assignments and files a library can have for the indexes to be built at
// start-up. On a bigger one that locks the database for a minute or more, so
// the media server's "Speed Up Searches" job does it when the user asks.
const STARTUP_TAG_LIMIT = 1_000_000;
const STARTUP_MEDIA_LIMIT = 200_000;

/** Creates a small library's missing search indexes and drops redundant ones. */
export async function ensureSearchIndexes(db: Connection): Promise<void> {
  // A compact library's tag table is a view, which can't have indexes; the
  // tables behind it come with theirs.
  if (await isCompact(db)) {
    await db.run(MEDIA_INDEX);
    return;
  }
  // The highest rowid stands in for a count, which would read the table.
  const last = await db.get(
    'SELECT (SELECT MAX(rowid) FROM media_tag_by_category) AS tags, (SELECT MAX(rowid) FROM media) AS files'
  );
  if (last?.tags > STARTUP_TAG_LIMIT || last?.files > STARTUP_MEDIA_LIMIT) {
    return;
  }
  for (const sql of SEARCH_INDEXES) await db.run(sql);
  for (const name of REDUNDANT_INDEXES) {
    await db.run(`DROP INDEX IF EXISTS ${name}`);
  }
}
