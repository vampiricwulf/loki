import {
  censorLevel,
  collapseSimilar,
  indexSimilarSets,
  lookAlikes,
} from '../renderer/similar-sets';
import {
  fullView,
  libraryView,
  similarCount,
  similarFound,
  viewIndexOf,
  viewSize,
} from '../renderer/library-view';

const item = (path: string, extra = {}) => ({ path, mtimeMs: 0, ...extra });
const paths = (items: { path: string }[]) => items.map((i) => i.path);
// item -> how many files of the list it stands for, itself among them.
const standsFor = ({ behind }: { behind: Map<string, string> }) => {
  const counts = new Map<string, number>();
  behind.forEach((to) => counts.set(to, (counts.get(to) ?? 1) + 1));
  return counts;
};

// The server lists each set's sharpest file first.
const sets = indexSimilarSets({
  runAt: 1,
  threshold: 98,
  sets: [
    ['big.png', 'mid.png', 'small.png'],
    ['x1.png', 'x2.png'],
  ],
});

let load = 0;
const context = (library: any[], extra: any = {}): any => ({
  libraryLoadId: `similar-${(load += 1)}`,
  textFilter: '',
  library,
  cursor: 0,
  settledQuery: { predicates: [] },
  similarSets: sets,
  ...extra,
  settings: {
    filters: 'all',
    sortBy: 'name',
    groupSimilar: true,
    ...extra.settings,
  },
});

describe('collapseSimilar', () => {
  test('keeps the sharpest file that is listed, where the sort put it', () => {
    const list = ['small.png', 'other.png', 'mid.png', 'x2.png'].map((p) =>
      item(p)
    );
    const found = collapseSimilar(list, sets);
    const { items } = found;
    const counts = standsFor(found);
    expect(paths(items)).toEqual(['other.png', 'mid.png', 'x2.png']);
    expect(items[1]).toBe(list[2]);
    expect(counts.get('mid.png')).toBe(2);
    expect(counts.has('other.png')).toBe(false);
    expect(counts.has('x2.png')).toBe(false);
  });

  test('leaves marks inside a file alone', () => {
    const list = [
      item('big.png', { timeStamp: 3 }),
      item('mid.png'),
      item('small.png'),
    ];
    const found = collapseSimilar(list, sets);
    const { items } = found;
    const counts = standsFor(found);
    expect(paths(items)).toEqual(['big.png', 'mid.png']);
    expect(counts.get('mid.png')).toBe(2);
  });

  test('one file listed twice is neither hidden nor counted twice', () => {
    const list = [item('big.png'), item('big.png'), item('x1.png')];
    const found = collapseSimilar(list, sets);
    const { items } = found;
    const counts = standsFor(found);
    expect(items).toHaveLength(3);
    expect(counts.size).toBe(0);
  });

  test('the same list comes back when nothing collapses', () => {
    const list = [item('a.png'), item('x1.png')];
    expect(collapseSimilar(list, sets).items).toBe(list);
  });
});

describe('libraryView with similar sets', () => {
  const library = ['big.png', 'mid.png', 'z.png'].map((p) => item(p));

  test('collapses, while fullView keeps every file', () => {
    const c = context(library);
    expect(paths(libraryView(c))).toEqual(['big.png', 'z.png']);
    expect(paths(fullView(c))).toEqual(['big.png', 'mid.png', 'z.png']);
    // small.png is not in this list, and is in the side bar all the same.
    expect(similarCount(c, library[0])).toBe(3);
    expect(similarCount(c, library[2])).toBe(1);
    expect(similarCount(c, item('big.png', { timeStamp: 3 }))).toBe(1);
    expect(viewSize(c)).toBe('2 items (3 files)');
    expect(viewSize(context([item('a.png')]))).toBe('1 item');
    expect(libraryView(c)).toBe(libraryView(c));
  });

  test.each([
    ['grouping off', { settings: { groupSimilar: false } }],
    ['no sets yet', { similarSets: null }],
    ['battle', { settings: { sortBy: 'battle' } }],
    ['similarity order', { settings: { sortBy: 'similarity' } }],
    ['a folder still loading', { settings: { sortBy: 'stream' } }],
    [
      'a similarity search',
      { settledQuery: { predicates: [{ type: 'similar', value: 'a.png' }] } },
    ],
    [
      'a duplicate group',
      { settledQuery: { predicates: [{ type: 'dupe', value: '4' }] } },
    ],
  ])('shows every file: %s', (_name, extra) => {
    const c = context(library, extra);
    expect(libraryView(c)).toHaveLength(3);
    expect(similarCount(c, library[0])).toBe(1);
  });

  test('a file left out of a search does not stop the rest from grouping', () => {
    const c = context(library, {
      settledQuery: {
        predicates: [{ type: 'dupe', value: 'any', exclude: true }],
      },
    });
    expect(libraryView(c)).toHaveLength(2);
  });

  test('finds a hidden file by the item that stands for it', () => {
    const c = context(library);
    expect(viewIndexOf(c, 'z.png')).toBe(1);
    expect(viewIndexOf(c, 'mid.png')).toBe(0);
    expect(viewIndexOf(c, 'small.png')).toBe(0); // deleted, its set is listed
    expect(viewIndexOf(c, 'gone.png')).toBe(-1);
  });
});

// Two files of different sets can look alike while neither looks like the
// other set's best file. The whole library lists neither: both are behind
// their set's best file. A search without those would list both.
describe('look-alikes in other sets', () => {
  // a2 looks like b2 and like lone.png, which is in no set. Best first they
  // are a2, b2, lone: only the order of the ranks counts.
  const linked = indexSimilarSets({
    runAt: 1,
    threshold: 98,
    sets: [
      ['a1.png', 'a2.png', 'a3.png'],
      ['b1.png', 'b2.png', 'b3.png'],
    ],
    near: {
      paths: ['lone.png', 'b2.png', 'a2.png'],
      ids: [7, 5, 3],
      ranks: [30, 20, 10],
      // 99 is a file that has gone since the job ran.
      lists: [[3], [99], [5]],
    },
  });
  const collapse = (...files: string[]) =>
    collapseSimilar(
      files.map((p) => item(p)),
      linked
    );

  test('the whole library lists what the sets alone would', () => {
    const found = collapse(
      'lone.png',
      'b2.png',
      'b1.png',
      'a3.png',
      'a2.png',
      'a1.png'
    );
    const { items } = found;
    const counts = standsFor(found);
    expect(paths(items)).toEqual(['lone.png', 'b1.png', 'a1.png']);
    expect([...counts].sort()).toEqual([
      ['a1.png', 3],
      ['b1.png', 2],
    ]);
  });

  test('a list without the best files shows the better of two look-alikes', () => {
    const { items, behind } = collapse(
      'lone.png',
      'b2.png',
      'a3.png',
      'a2.png'
    );
    expect(paths(items)).toEqual(['a2.png']);
    // The file of its set, and the two it looks like.
    expect([...behind].sort()).toEqual([
      ['a3.png', 'a2.png'],
      ['b2.png', 'a2.png'],
      ['lone.png', 'a2.png'],
    ]);
  });

  test('two files that both look like a third one are not hidden without it', () => {
    const found = collapse('lone.png', 'b2.png', 'a3.png');
    const { items } = found;
    const counts = standsFor(found);
    expect(paths(items)).toEqual(['lone.png', 'b2.png', 'a3.png']);
    expect(counts.size).toBe(0);
  });

  test('the rest of a set stays listed when its best file here is behind another', () => {
    // b3 looks like neither a2 nor b2's stand-in: without an item of its own
    // nothing would lead to it.
    const found = collapse('b3.png', 'b2.png', 'a2.png');
    const { items, behind } = found;
    const counts = standsFor(found);
    expect(paths(items)).toEqual(['b3.png', 'a2.png']);
    expect([...counts]).toEqual([['a2.png', 2]]);
    expect(behind.get('b2.png')).toBe('a2.png');
    expect(behind.has('b3.png')).toBe(false);
  });

  test('a file stays behind the item of its own set when that is listed', () => {
    // a2 looks like b1, the best file of another set, which is listed too.
    // Either would do; its own set is where one looks for it.
    const both = indexSimilarSets({
      runAt: 1,
      threshold: 98,
      sets: [
        ['a1.png', 'a2.png'],
        ['b1.png', 'b2.png'],
      ],
      near: {
        paths: ['a2.png', 'b1.png'],
        ids: [1, 2],
        ranks: [2, 1],
        lists: [[2], []],
      },
    });
    const list = ['a1.png', 'a2.png', 'b1.png', 'b2.png'].map((p) => item(p));
    const found = collapseSimilar(list, both);
    const { items, behind } = found;
    const counts = standsFor(found);
    expect(paths(items)).toEqual(['a1.png', 'b1.png']);
    expect([...counts].sort()).toEqual([
      ['a1.png', 2],
      ['b1.png', 2],
    ]);
    expect(behind.get('a2.png')).toBe('a1.png');
  });

  test('a file that is behind another hides nothing itself', () => {
    // x looks like y, and y like z; z does not look like x.
    const chain = indexSimilarSets({
      runAt: 1,
      threshold: 98,
      sets: [],
      near: {
        paths: ['z.png', 'y.png', 'x.png'],
        ids: [1, 2, 3],
        ranks: [3, 2, 1],
        lists: [[2], [3], []],
      },
    });
    const list = ['z.png', 'y.png', 'x.png'].map((p) => item(p));
    const found = collapseSimilar(list, chain);
    const { items } = found;
    const counts = standsFor(found);
    expect(paths(items)).toEqual(['z.png', 'x.png']);
    expect([...counts]).toEqual([['x.png', 2]]);
  });

  test('marks inside a file stay, and a file listed twice counts once', () => {
    const list = [
      item('b2.png', { timeStamp: 3 }),
      item('b2.png'),
      item('a2.png'),
      item('a2.png'),
    ];
    const found = collapseSimilar(list, linked);
    const { items } = found;
    const counts = standsFor(found);
    expect(items).toEqual([list[0], list[2]]);
    expect(counts.get('a2.png')).toBe(2);
  });

  test('copies in another set count once where copies are hidden', () => {
    const copies = indexSimilarSets({
      runAt: 1,
      threshold: 98,
      sets: [
        ['a1.png', 'a2.png'],
        ['b1.png', 'b2.png', 'b3.png'],
      ],
      // b3 is a copy of b2, and looks the same as it.
      copies: [
        [0, 1],
        [0, 1, 1],
      ],
      matches: [
        [0, 1],
        [0, 1, 1],
      ],
      near: {
        paths: ['a2.png', 'b2.png', 'b3.png'],
        ids: [1, 2, 3],
        ranks: [1, 2, 3],
        lists: [[], [1], [1]],
      },
    });
    const list = ['a2.png', 'b2.png', 'b3.png'].map((p) => item(p));
    const c = (similarHide: string) =>
      context(list, { similarSets: copies, settings: { similarHide } });
    expect(paths(libraryView(c('off')))).toEqual(['a2.png']);
    // Itself, a1 of its set, and b2 and b3.
    expect(similarCount(c('off'), list[0])).toBe(4);
    expect(similarCount(c('copies'), list[0])).toBe(3);
    expect(similarCount(c('matches'), list[0])).toBe(3);
  });

  test("the side bar gets a file's set and the files it looks like elsewhere", () => {
    expect(lookAlikes(linked, 'a2.png')).toEqual([
      'a1.png',
      'a2.png',
      'a3.png',
      'b2.png',
      'lone.png',
    ]);
    expect(lookAlikes(linked, 'lone.png')).toEqual(['a2.png']);
    expect(lookAlikes(linked, 'b1.png')).toEqual([
      'b1.png',
      'b2.png',
      'b3.png',
    ]);
    expect(lookAlikes(linked, 'other.png')).toEqual([]);
  });

  test('the list finds a file behind a look-alike by that one, and counts it', () => {
    const c = context(
      ['a2.png', 'a3.png', 'b2.png', 'b3.png', 'lone.png'].map((p) => item(p)),
      { similarSets: linked }
    );
    expect(paths(libraryView(c))).toEqual(['a2.png', 'b3.png']);
    expect(viewIndexOf(c, 'b2.png')).toBe(0);
    expect(viewIndexOf(c, 'lone.png')).toBe(0);
    expect(viewIndexOf(c, 'b3.png')).toBe(1);
    expect(viewIndexOf(c, 'b1.png')).toBe(1); // not here, its set is
    // What the side bar of each holds, a1 and b1 with them: they are not in
    // this list. b2 is in both bars, as it looks like a2 and is of b3's set.
    expect(similarCount(c, item('a2.png'))).toBe(5);
    expect(similarCount(c, item('b3.png'))).toBe(3);
    // Of those, this list has a2, a3, b2 and lone, and b3 and b2.
    expect(similarFound(c, item('a2.png'))).toBe(4);
    expect(similarFound(c, item('b3.png'))).toBe(2);
    expect(viewSize(c)).toBe('2 items (5 files)');
  });

  // Any library and any search: no two listed files look alike or share a
  // set, every file is listed or behind a listed one that it looks like or
  // shares a set with, and the list is the one that going through the files
  // best first gives.
  test('holds for random sets, look-alikes and searches', () => {
    let seed = 7;
    const random = (below: number) => {
      seed = (seed * 1103515245 + 12345) % 2147483648;
      return seed % below;
    };
    for (let round = 0; round < 300; round += 1) {
      // File i is the i-th best of the library.
      const files = Array.from({ length: 4 + random(40) }, (_, i) => `f${i}`);
      const setOf = files.map(() => random(Math.ceil(files.length / 3)));
      const bySet = new Map<number, string[]>();
      files.forEach((f, i) =>
        bySet.set(setOf[i], [...(bySet.get(setOf[i]) ?? []), f])
      );
      const sets = [...bySet.values()].filter((set) => set.length > 1);
      const inSet = new Map<string, number>();
      sets.forEach((set, n) => set.forEach((f) => inSet.set(f, n)));
      const alike = new Set<string>();
      const lists = files.map(() => [] as number[]);
      for (let n = random(files.length * 2); n > 0; n -= 1) {
        const a = random(files.length);
        const b = random(files.length);
        const apart =
          inSet.get(files[a]) === undefined ||
          inSet.get(files[a]) !== inSet.get(files[b]);
        if (a !== b && apart && !alike.has(`${a},${b}`)) {
          alike.add(`${a},${b}`).add(`${b},${a}`);
          lists[a].push(b + 1);
        }
      }
      const linkedFiles = files
        .map((_, i) => i)
        .filter((i) => [...alike].some((pair) => pair.startsWith(`${i},`)));
      // Handed over in no particular order.
      const shuffled = linkedFiles
        .map((i) => ({ i, key: random(1000) }))
        .sort((a, b) => a.key - b.key)
        .map(({ i }) => i);
      const index = indexSimilarSets({
        runAt: 1,
        threshold: 98,
        sets,
        near: {
          paths: shuffled.map((i) => files[i]),
          ids: shuffled.map((i) => i + 1),
          ranks: shuffled.map((i) => i * 3),
          lists: shuffled.map((i) => lists[i]),
        },
      });
      const found = files
        .map((_, i) => i)
        .filter(() => random(3) > 0)
        .map((i) => ({ i, key: random(1000) }))
        .sort((a, b) => a.key - b.key)
        .map(({ i }) => i);
      const covers = (a: number, b: number) =>
        alike.has(`${a},${b}`) ||
        (inSet.get(files[a]) !== undefined &&
          inSet.get(files[a]) === inSet.get(files[b]));
      const want = new Set<number>();
      [...found]
        .sort((a, b) => a - b)
        .forEach((i) => {
          if (![...want].some((kept) => covers(kept, i))) want.add(i);
        });
      const { items, behind } = collapseSimilar(
        found.map((i) => item(files[i])),
        index
      );
      expect(paths(items)).toEqual(
        found.filter((i) => want.has(i)).map((i) => files[i])
      );
      found
        .filter((i) => !want.has(i))
        .forEach((i) => {
          const keeper = files.indexOf(behind.get(files[i]) ?? '');
          expect(want.has(keeper) && covers(keeper, i)).toBe(true);
        });
      expect(behind.size).toBe(found.length - want.size);
    }
  });
});

describe('how censored a file is', () => {
  const told = indexSimilarSets({
    runAt: 1,
    threshold: 98,
    sets: [['clean.png', 'steam.png', 'bars.png']],
    censored: [[0, 1, 2]],
    near: {
      paths: ['far.png', 'bars.png', 'best.png'],
      ids: [1, 2, 3],
      // Not in the order of the paths: the levels go with the paths.
      ranks: [2, 1, 0],
      lists: [[2], [], []],
      censored: [2, 2, 0],
    },
  });

  test('is told for the files of a set', () => {
    expect(censorLevel(told, 'clean.png')).toBe(0);
    expect(censorLevel(told, 'steam.png')).toBe(1);
    expect(censorLevel(told, 'bars.png')).toBe(2);
  });

  test('is told for a file in no set that looks like one in a set', () => {
    expect(censorLevel(told, 'far.png')).toBe(2);
    expect(censorLevel(told, 'best.png')).toBe(0);
  });

  test('is not known for other files, or from a server that says none', () => {
    expect(censorLevel(told, 'elsewhere.png')).toBeUndefined();
    expect(censorLevel(null, 'clean.png')).toBeUndefined();
    expect(censorLevel(sets, 'big.png')).toBeUndefined();
  });
});
