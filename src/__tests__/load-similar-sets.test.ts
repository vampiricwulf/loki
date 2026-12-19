// The query runs on the SQLite inside the sqlite3 package the app ships, which
// is older than the server's and the dev tree's; a mocked database would not
// notice a construct it lacks.
import { Database } from '../main/database';
import { loadSimilarSets } from '../main/similar-sets';

jest.mock('electron', () => ({ app: {} }));

let db: Database;

beforeEach(async () => {
  db = new Database(':memory:');
  await db.run(
    'CREATE TABLE media (path TEXT PRIMARY KEY, width INTEGER, height INTEGER, size INTEGER)'
  );
  await db.run(
    'CREATE TABLE media_tag_by_category (media_path TEXT, tag_label TEXT, category_label TEXT)'
  );
});

const tables = async () => {
  await db.run(
    'CREATE TABLE similar_member (media_path TEXT PRIMARY KEY, set_id INTEGER)'
  );
  await db.run(
    'CREATE TABLE similar_state (id INTEGER PRIMARY KEY, model TEXT, threshold REAL, run_at INTEGER)'
  );
};

const add = async (
  path: string,
  set: number,
  dims: (number | null)[] | null = [10, 10, 1]
) => {
  if (dims)
    await db.run('INSERT INTO media VALUES (?, ?, ?, ?)', [path, ...dims]);
  await db.run('INSERT INTO similar_member VALUES (?, ?)', [path, set]);
};

const load = async () => {
  const answer = await loadSimilarSets(db)();
  return { ...answer, sets: JSON.parse(answer.sets) };
};

test('a library the job never ran on has no sets', async () => {
  expect(await load()).toEqual({ runAt: 0, threshold: 0, sets: [] });
  await tables();
  expect(await load()).toEqual({ runAt: 0, threshold: 0, sets: [] });
});

test('each set lists the most pixels first, then the bigger file, then the shorter path', async () => {
  await tables();
  await db.run("INSERT INTO similar_state VALUES (1, 'm', 98, 1700000000)");
  await add('unknown', 1, [null, null, null]);
  await add('small', 1, [10, 10, 900]);
  await add('tall', 1, [10, 400, 1]);
  await add('b-copy', 2, [20, 20, 5]);
  await add('b', 2, [20, 20, 5]);
  await add('b-heavy', 2, [20, 20, 6]);
  const { sets, ...rest } = await load();
  expect(rest).toEqual({ runAt: 1700000000, threshold: 98 });
  expect(sets).toHaveLength(2);
  expect(sets).toEqual(
    expect.arrayContaining([
      ['tall', 'small', 'unknown'],
      ['b-heavy', 'b', 'b-copy'],
    ])
  );
});

test('the least censored file comes first, whatever its size', async () => {
  await tables();
  await db.run("INSERT INTO similar_state VALUES (1, 'm', 98, 1)");
  // Larger files are more censored, so size alone would give the reverse.
  const files: [string, string[]][] = [
    ['untagged', ['1girl']],
    ['clean', ['uncensored', 'censored text']],
    ['steam', ['steam censor', 'censored']],
    ['disputed', ['uncensored', 'censored', 'mosaic censoring']],
    ['plain', ['censored']],
    ['mosaic', ['mosaic censoring', 'convenient censoring']],
  ];
  for (const [i, [path, tags]] of files.entries()) {
    await add(path, 1, [100, 100 + i, 1]);
    for (const tag of tags)
      await db.run('INSERT INTO media_tag_by_category VALUES (?, ?, ?)', [
        path,
        tag,
        'Suggested',
      ]);
  }
  expect((await load()).sets).toEqual([
    ['clean', 'untagged', 'disputed', 'steam', 'mosaic', 'plain'],
  ]);
});

test('a file no longer in the library leaves its set, and a set of one is none', async () => {
  await tables();
  await db.run("INSERT INTO similar_state VALUES (1, 'm', 98, 1)");
  await add('a', 1);
  await add('a2', 1);
  await add('gone', 1, null);
  await add('b', 2);
  await add('gone-too', 2, null);
  expect((await load()).sets).toEqual([['a', 'a2']]);
});
