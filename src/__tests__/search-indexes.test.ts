import fs from 'fs';
import path from 'path';
import { ensureSearchIndexes } from '../main/search-indexes';

const fakeDb = (tags: number | null, files: number | null = null) => {
  const ran: string[] = [];
  return {
    ran,
    get: async () => ({ tags, files }),
    run: async (sql: string) => {
      ran.push(sql);
      return { id: 0, changes: 0 };
    },
  };
};

test('creates the same indexes as the server, so neither program adds a second set', async () => {
  const db = fakeDb(null);
  await ensureSearchIndexes(db);
  const go = fs.readFileSync(
    path.join(__dirname, '../../media-server/media/search_indexes.go'),
    'utf8'
  );
  expect(db.ran).toHaveLength(2);
  expect(db.ran).toEqual(go.match(/CREATE INDEX IF NOT EXISTS[^`]*/g));
});

test('leaves a big library to the job: building them locks its database', async () => {
  const small = fakeDb(1_000_000);
  const big = fakeDb(1_000_001);
  await ensureSearchIndexes(small);
  await ensureSearchIndexes(big);
  const manyFiles = fakeDb(0, 200_001);
  await ensureSearchIndexes(manyFiles);
  expect(manyFiles.ran).toEqual([]);
  expect(small.ran).not.toEqual([]);
  expect(big.ran).toEqual([]);
});
