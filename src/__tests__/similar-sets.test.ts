import { collapseSimilar, indexSimilarSets } from '../renderer/similar-sets';
import {
  fullView,
  libraryView,
  similarCount,
  viewIndexOf,
  viewSize,
} from '../renderer/library-view';

const item = (path: string, extra = {}) => ({ path, mtimeMs: 0, ...extra });
const paths = (items: { path: string }[]) => items.map((i) => i.path);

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
    const { items, counts } = collapseSimilar(list, sets);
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
    const { items, counts } = collapseSimilar(list, sets);
    expect(paths(items)).toEqual(['big.png', 'mid.png']);
    expect(counts.get('mid.png')).toBe(2);
  });

  test('one file listed twice is neither hidden nor counted twice', () => {
    const list = [item('big.png'), item('big.png'), item('x1.png')];
    const { items, counts } = collapseSimilar(list, sets);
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
    expect(similarCount(c, library[0])).toBe(2);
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
