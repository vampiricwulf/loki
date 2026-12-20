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
    'CREATE TABLE media (path TEXT PRIMARY KEY, width INTEGER, height INTEGER, size INTEGER, hash TEXT)'
  );
  await db.run(
    'CREATE TABLE media_tag_by_category (media_path TEXT, tag_label TEXT, category_label TEXT)'
  );
});

const tables = async (look = ', look INTEGER NOT NULL DEFAULT 0') => {
  await db.run(
    `CREATE TABLE similar_member (media_path TEXT PRIMARY KEY, set_id INTEGER${look})`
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
    await db.run(
      'INSERT INTO media (path, width, height, size) VALUES (?, ?, ?, ?)',
      [path, ...dims]
    );
  await db.run(
    'INSERT INTO similar_member (media_path, set_id) VALUES (?, ?)',
    [path, set]
  );
};

const load = async () => {
  const answer = await loadSimilarSets(db)();
  return {
    ...answer,
    sets: JSON.parse(answer.sets),
    copies: JSON.parse(answer.copies),
    matches: JSON.parse(answer.matches),
    censored: JSON.parse(answer.censored),
    near: JSON.parse(answer.near),
  };
};

const noNear = { paths: [], ids: [], ranks: [], lists: [], censored: [] };

test('a library the job never ran on has no sets', async () => {
  expect(await load()).toEqual({
    runAt: 0,
    threshold: 0,
    sets: [],
    copies: [],
    matches: [],
    censored: [],
    near: noNear,
  });
  await tables();
  expect(await load()).toEqual({
    runAt: 0,
    threshold: 0,
    sets: [],
    copies: [],
    matches: [],
    censored: [],
    near: noNear,
  });
});

test('matches name the first file with the same look and censor level in the set', async () => {
  await tables();
  await db.run("INSERT INTO similar_state VALUES (1, 'm', 98, 1)");
  // [path, set, width, look]; a look of 0 is from a run that recorded none.
  const files: [string, number, number, number][] = [
    ['big', 1, 90, 1],
    ['resaved', 1, 80, 1],
    ['other', 1, 70, 3],
    ['old-run', 1, 60, 0],
    ['old-run2', 1, 50, 0],
    ['censored', 1, 85, 1],
    ['censored-small', 1, 40, 1],
    // The same number in another set is another look.
    ['x', 2, 50, 1],
    ['xx', 2, 40, 1],
  ];
  for (const [path, set, width, look] of files) {
    await add(path, set, [width, 1, 1]); // eslint-disable-line no-await-in-loop
    await db.run('UPDATE similar_member SET look = ? WHERE media_path = ?', [
      look,
      path,
    ]); // eslint-disable-line no-await-in-loop
  }
  for (const path of ['censored', 'censored-small'])
    await db.run('INSERT INTO media_tag_by_category VALUES (?, ?, ?)', [
      path,
      'mosaic censoring',
      'Suggested',
    ]); // eslint-disable-line no-await-in-loop
  const { sets, matches, censored } = await load();
  const one = sets.findIndex((s: string[]) => s[0] === 'big');
  expect(sets[one]).toEqual([
    'big',
    'resaved',
    'other',
    'old-run',
    'old-run2',
    'censored',
    'censored-small',
  ]);
  expect(matches[one]).toEqual([0, 0, 2, 3, 4, 5, 5]);
  expect(censored[one]).toEqual([0, 0, 0, 0, 0, 2, 2]);
  expect(matches[1 - one]).toEqual([0, 0]);
});

test('a library whose sets were stored before looks has no matches', async () => {
  await tables('');
  await db.run("INSERT INTO similar_state VALUES (1, 'm', 98, 1)");
  await add('a', 1, [20, 1, 1]);
  await add('b', 1, [10, 1, 1]);
  expect(await load()).toMatchObject({ sets: [['a', 'b']], matches: [[0, 1]] });
});

test('copies name the first file with the same hash and size in the set', async () => {
  await tables();
  await db.run("INSERT INTO similar_state VALUES (1, 'm', 98, 1)");
  const files: [string, number, number, string | null][] = [
    ['big', 1, 90, 'h'],
    ['a', 1, 50, 'h'],
    ['aa', 1, 50, 'h'],
    ['aaa', 1, 50, 'other'],
    // Not hashed: as far as anyone knows, like no other.
    ['b1', 1, 40, null],
    ['b22', 1, 40, null],
    ['c1', 1, 30, ''],
    ['c22', 1, 30, ''],
    // The same contents in another set.
    ['x', 2, 50, 'h'],
    ['xx', 2, 50, 'h'],
  ];
  for (const [path, set, size, hash] of files) {
    await add(path, set, [10, 10, size]); // eslint-disable-line no-await-in-loop
    await db.run('UPDATE media SET hash = ? WHERE path = ?', [hash, path]); // eslint-disable-line no-await-in-loop
  }
  const { sets, copies } = await load();
  const of = new Map(sets.map((s: string[], i: number) => [s[0], i]));
  const one = of.get('big') as number;
  const two = of.get('x') as number;
  expect(sets[one]).toHaveLength(8);
  const firsts = sets[one].map(
    (_: string, i: number) => sets[one][copies[one][i]]
  );
  expect(firsts).toEqual(sets[one].map((p: string) => (p === 'aa' ? 'a' : p)));
  expect(copies[two]).toEqual([0, 0]);
});

// The hash covers only the start of a large file. The media server's Hash
// step gives files with the same bytes one content number, and reads large
// ones to the end when they start alike.
test('copies are told apart by the whole file once the server identified them', async () => {
  await tables();
  await db.run("INSERT INTO similar_state VALUES (1, 'm', 98, 1)");
  await db.run('ALTER TABLE media ADD COLUMN content_id INTEGER');
  await db.run(
    'CREATE TABLE content (id INTEGER PRIMARY KEY, size INTEGER, head TEXT, whole TEXT)'
  );
  await db.run(
    "INSERT INTO content VALUES (1, 9, 'h', 'w1'), (2, 9, 'h', 'w2'), (3, 9, 'h', '')"
  );
  const files: [string, number | null][] = [
    ['a', 1],
    ['b', 1],
    ['c', 2],
    // No whole-file hash on record, and never identified: by hash and size.
    ['d', 3],
    ['e', null],
    ['f', null],
  ];
  for (const [path, content] of files) {
    await add(path, 1, [10, 10, 9]); // eslint-disable-line no-await-in-loop
    // eslint-disable-next-line no-await-in-loop
    await db.run("UPDATE media SET hash = 'h', content_id = ? WHERE path = ?", [
      content,
      path,
    ]);
  }
  const { sets, copies } = await load();
  expect(sets[0]).toEqual(['a', 'b', 'c', 'd', 'e', 'f']);
  expect(copies[0]).toEqual([0, 0, 2, 3, 3, 3]);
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
  const { sets, copies, matches, censored, ...rest } = await load();
  expect(copies).toEqual([
    [0, 1, 2],
    [0, 1, 2],
  ]);
  expect(matches).toEqual(copies);
  expect(censored).toEqual([
    [0, 0, 0],
    [0, 0, 0],
  ]);
  expect(rest).toEqual({ runAt: 1700000000, threshold: 98, near: noNear });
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
  const answer = await load();
  expect(answer.sets).toEqual([
    ['clean', 'untagged', 'disputed', 'steam', 'mosaic', 'plain'],
  ]);
  // The viewer is told how censored each is.
  expect(answer.censored).toEqual([[0, 0, 1, 1, 2, 2]]);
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

const NEAR = `, look INTEGER NOT NULL DEFAULT 0,
  near_id INTEGER NOT NULL DEFAULT 0, near TEXT NOT NULL DEFAULT '[]'`;

test('files that look like one outside their set come with their place in the order of a set', async () => {
  await tables(NEAR);
  await db.run("INSERT INTO similar_state VALUES (1, 'm', 98, 1)");
  await add('a1', 1);
  await add('a2', 1, [20, 10, 1]);
  await add('b1', 2);
  await add('b2', 2, [10, 10, 2]);
  // In no set: a set of one is none.
  await add('alone', 3, [30, 10, 1]);
  await add('gone', 4, null);
  await db.run(
    "INSERT INTO media_tag_by_category VALUES ('alone', 'bar censor', 'Suggested')"
  );
  const near: [string, number, string][] = [
    ['a2', 1, '[2]'],
    ['b2', 2, '[]'],
    ['alone', 3, '[1,2,9]'],
    ['gone', 4, '[1]'],
  ];
  await Promise.all(
    near.map(([path, id, list]) =>
      db.run(
        'UPDATE similar_member SET near_id = ?, near = ? WHERE media_path = ?',
        [id, list, path]
      )
    )
  );
  const answer = await load();
  expect(answer.sets).toEqual([
    ['a2', 'a1'],
    ['b2', 'b1'],
  ]);
  const found = answer.near as {
    paths: string[];
    ids: number[];
    ranks: number[];
    lists: number[][];
    censored: number[];
  };
  const rows = found.paths
    .map((path, i) => ({
      path,
      id: found.ids[i],
      rank: found.ranks[i],
      list: found.lists[i],
      censored: found.censored[i],
    }))
    .sort((a, b) => a.rank - b.rank);
  // The larger one, then the heavier one, then the covered one. A file that
  // is no longer in the library is left out; its number stays in the lists.
  expect(rows.map(({ rank, ...row }) => row)).toEqual([
    { path: 'a2', id: 1, list: [2], censored: 0 },
    { path: 'b2', id: 2, list: [], censored: 0 },
    { path: 'alone', id: 3, list: [1, 2, 9], censored: 2 },
  ]);
});

test('a library whose sets were stored before look-alikes in other sets has none', async () => {
  await tables();
  await db.run("INSERT INTO similar_state VALUES (1, 'm', 98, 1)");
  await add('a', 1);
  await add('b', 1);
  const answer = await load();
  expect(answer.sets).toEqual([['a', 'b']]);
  expect(answer.near).toEqual(noNear);
});
