/** @jest-environment node */
// The viewer on a compact library (media-server/media/compact.go), where the
// tag table is a view: no ON CONFLICT, no rowid, and no changed-row counts.
jest.mock('electron', () => ({
  shell: { trashItem: jest.fn() },
}));

import fs from 'fs';
import os from 'os';
import path from 'path';
import { Database, initDB } from '../main/database';
import { forgetMedia, importFiles, moveMedia } from '../main/media';
import {
  createAssignment,
  deleteAssignment,
  renameTag,
} from '../main/taxonomy';

const schema: string[] = JSON.parse(
  fs.readFileSync(
    path.join(__dirname, '../../media-server/testdata/compact-schema.json'),
    'utf8'
  )
);

const event = {} as never;
const store = { get: (_key: string, fallback: unknown) => fallback } as never;

async function makeLibrary(compact: boolean): Promise<Database> {
  const db = new Database(':memory:');
  await db.ready;
  // eslint-disable-next-line no-await-in-loop
  if (compact) for (const sql of schema) await db.run(sql);
  await initDB(db);
  return db;
}

describe.each([
  ['ordinary', false],
  ['compact', true],
])('%s library', (_name, compact) => {
  let db: Database;
  const tags = () =>
    db.all(
      `SELECT media_path AS path, tag_label AS tag, category_label AS category, time_stamp AS time
       FROM media_tag_by_category ORDER BY 1, 2, 4`
    );
  const row = (file: string, tag: string, time = 0) => ({
    path: file,
    tag,
    category: 'General',
    time,
  });
  const assign = (files: string[], tag: string, time = 0) =>
    createAssignment(db, store)(event, [files, tag, 'General', time, false]);

  beforeEach(async () => {
    jest.spyOn(console, 'log').mockImplementation(() => undefined);
    db = await makeLibrary(compact);
    await db.run(`INSERT INTO media (path) VALUES ('/a/1.mp4'), ('/a/2.mp4')`);
  });
  afterEach(() => db.close());

  test('opens without complaint, twice', async () => {
    const warn = jest
      .spyOn(console, 'warn')
      .mockImplementation(() => undefined);
    await initDB(db);
    expect(warn).not.toHaveBeenCalled();
    expect(
      await db.get(
        `SELECT COUNT(*) AS n FROM sqlite_master WHERE name = 'idx_media_list'`
      )
    ).toEqual({ n: 1 });
  });

  test('tagging, again at a moment, and removing', async () => {
    await assign(['/a/1.mp4'], 'cat');
    await assign(['/a/1.mp4'], 'cat');
    await assign(['/a/1.mp4'], 'cat', 2.5);
    expect(await tags()).toEqual([
      row('/a/1.mp4', 'cat'),
      row('/a/1.mp4', 'cat', 2.5),
    ]);
    await deleteAssignment(db)(event, [
      '/a/1.mp4',
      { tag_label: 'cat', time_stamp: 2.5 },
    ]);
    expect(await tags()).toEqual([row('/a/1.mp4', 'cat')]);
  });

  test('renaming a tag', async () => {
    await assign(['/a/1.mp4'], 'cat');
    await renameTag(db)(event, ['cat', 'kitten']);
    expect(await tags()).toEqual([row('/a/1.mp4', 'kitten')]);
  });

  test('moving a folder reports the tags', async () => {
    await assign(['/a/1.mp4'], 'cat');
    await assign(['/a/2.mp4'], 'cat');
    const result = await moveMedia(db)(event, ['/a', '/b', true, false]);
    expect(result.rows['media_tag_by_category.media_path']).toBe(2);
    expect(result.total).toBe(4);
    expect(await tags()).toEqual([
      row('/b/1.mp4', 'cat'),
      row('/b/2.mp4', 'cat'),
    ]);
  });

  test('forgetting a file reports its tags', async () => {
    await assign(['/a/1.mp4'], 'cat');
    await assign(['/a/1.mp4'], 'dog');
    const result = await forgetMedia(db)(event, ['/a/1.mp4']);
    expect(result).toMatchObject({ media: 1, tags: 2 });
    expect(await tags()).toEqual([]);
  });

  test('importing with tags', async () => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'compact-'));
    try {
      const from = path.join(dir, 'x.jpg');
      fs.writeFileSync(from, 'x');
      const to = path.join(dir, 'to');
      await (importFiles as any)(db)(event, [
        {
          files: [from],
          destination: to,
          move: false,
          tags: [{ label: 'cat', category: 'General' }],
        },
      ]);
      expect(await tags()).toEqual([row(path.join(to, 'x.jpg'), 'cat')]);
    } finally {
      fs.rmSync(dir, { recursive: true });
    }
  });
});
