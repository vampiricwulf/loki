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
  getCategoryCount,
  getTagCount,
  renameTag,
} from '../main/taxonomy';
import { finishSwitch, NewerLibraryError, searchSQL } from '../main/compact';
import { buildMediaQuery, FilteringMode } from '../main/query-sql';
import type { Predicate } from '../renderer/query/types';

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

  test('asks for the layout once', async () => {
    const get = jest.spyOn(db, 'get');
    await searchSQL(db, 'SELECT 1');
    await searchSQL(db, 'SELECT 1');
    expect(get).not.toHaveBeenCalled();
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

// Every kind of search, on the same files in both layouts. The random searches
// are in media-server/media_query_compact_test.go; both programs use the same
// rewrites.
test('searches and counts give the same on both layouts', async () => {
  jest.spyOn(console, 'log').mockImplementation(() => undefined);
  const is = (type: Predicate['type'], value: string, more = {}) =>
    ({ type, value, exclude: false, ...more } as Predicate);
  const not = (type: Predicate['type'], value: string) =>
    is(type, value, { exclude: true });
  const any = (type: Predicate['type'], value: string) =>
    is(type, value, { any: true });
  const or = (type: Predicate['type'], value: string) =>
    is(type, value, { join: 'OR' });
  const searches: [FilteringMode, Predicate[]][] = [
    ['LINE', []],
    ['AND', [is('tag', 'cat')]],
    ['AND', [is('tag', 'cat'), is('tag', 'dog')]],
    ['AND', [is('tag', 'cat'), not('category', 'Other')]],
    ['AND', [is('category', 'Other'), not('tag', 'cat')]],
    ['AND', [not('tag', 'cat')]],
    ['OR', [is('tag', 'cat'), or('tag', 'dog')]],
    ['OR', [is('category', 'General'), or('category', 'Other')]],
    ['AND', [is('tag', 'cat'), or('category', 'Other'), not('tag', 'dog')]],
    ['LINE', [is('tag', 'cat'), not('tagword', 'dog')]],
    ['LINE', [is('term', 'ca')]],
    ['LINE', [is('category', 'Other'), any('tag', 'cat'), any('term', 'x')]],
    ['LINE', [any('tag', 'cat'), any('tag', 'dog')]],
    ['LINE', [is('tag', 'CAT', { unresolved: true })]],
    ['LINE', [is('tagword', 'do', { namespace: 'other' })]],
  ];
  const answers = await Promise.all(
    [false, true].map(async (compact) => {
      const db = await makeLibrary(compact);
      await db.run(`INSERT INTO media (path, width) VALUES
        ('/1.jpg', 1), ('/2.jpg', 2), ('/cat.jpg', 3), ('/4.jpg', NULL)`);
      await db.run(
        `INSERT INTO category (label) VALUES ('General'), ('Other')`
      );
      await db.run(`INSERT INTO tag (label, category_label) VALUES
        ('cat', 'General'), ('dog', 'Other')`);
      await db.run(`INSERT INTO media_tag_by_category
        (media_path, tag_label, category_label, weight, time_stamp) VALUES
        ('/1.jpg', 'cat', 'General', 1, 0), ('/1.jpg', 'cat', 'General', 2, 3),
        ('/1.jpg', 'dog', 'Other', 1, 0), ('/2.jpg', 'dog', 'Other', 1, 0),
        ('/4.jpg', 'cat', 'General', NULL, 0)`);
      const result: unknown[] = [
        await getTagCount(db)(event, ['cat']),
        await getCategoryCount(db)(event, ['Other']),
        await getCategoryCount(db)(event, ['Other', 1]),
      ];
      for (const [mode, predicates] of searches) {
        const { sql, params } = buildMediaQuery(predicates, mode);
        const query = await searchSQL(db, sql);
        expect(query.includes('media_tag_by_category')).toBe(
          !compact && sql.includes('media_tag_by_category')
        );
        const rows = await db.all(query, params);
        result.push(rows.map((r: any) => JSON.stringify(r)).sort());
      }
      await db.close();
      return result;
    })
  );
  expect(answers[1]).toEqual(answers[0]);
  expect(answers[0].slice(0, 3)).toEqual([3, 2, 1]);
});

test('a library of a newer version is refused', async () => {
  const db = new Database(':memory:');
  await db.ready;
  await db.run('PRAGMA user_version = 2');
  await expect(initDB(db)).rejects.toThrow(NewerLibraryError);
  expect(await db.all('SELECT name FROM sqlite_master')).toEqual([]);
  await db.close();
});

test('an interrupted switch is finished, and nothing else renamed', () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'switch-'));
  const library = path.join(dir, 'media.db');
  try {
    finishSwitch(library);
    fs.writeFileSync(`${library}.compact`, 'new');
    finishSwitch(library);
    expect(fs.existsSync(library)).toBe(false);
    fs.writeFileSync(`${library}.before-compact`, 'old');
    finishSwitch(library);
    expect(fs.readFileSync(library, 'utf8')).toBe('new');
    // Only the old one is left.
    fs.rmSync(library);
    fs.writeFileSync(`${library}.before-compact`, 'old');
    finishSwitch(library);
    expect(fs.readFileSync(library, 'utf8')).toBe('old');
    fs.writeFileSync(library, 'new');
    fs.writeFileSync(`${library}.before-compact`, 'old');
    fs.writeFileSync(`${library}.compact`, 'newer');
    finishSwitch(library);
    expect(fs.readFileSync(library, 'utf8')).toBe('new');
  } finally {
    fs.rmSync(dir, { recursive: true });
  }
});
