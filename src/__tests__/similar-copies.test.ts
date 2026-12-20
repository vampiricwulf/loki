import {
  storedSimilar,
  withoutCopies,
} from '../renderer/components/detail/similar-bar-items';
import {
  libraryView,
  similarCount,
  similarFound,
  similarLabel,
} from '../renderer/library-view';
import { indexSimilarSets } from '../renderer/similar-sets';
import type { SimilarHideOption } from '../settings';

const item = (path: string) => ({ path, mtimeMs: 0 });
const raw = {
  runAt: 1,
  threshold: 98,
  sets: [
    ['a', 'a2', 'b', 'b2'],
    ['c', 'c2'],
  ],
};
const sets = indexSimilarSets({
  ...raw,
  copies: [
    [0, 0, 2, 2],
    [0, 0],
  ],
});

test('an item counts exact copies only while they are shown', () => {
  const library = ['a', 'a2', 'b', 'b2', 'c', 'c2'].map(item);
  const context = (hide: boolean | string, similarSets = sets): any => ({
    libraryLoadId: 'copies',
    textFilter: '',
    library,
    settledQuery: { predicates: [] },
    similarSets,
    settings: {
      filters: 'all',
      sortBy: 'name',
      groupSimilar: true,
      // eslint-disable-next-line no-nested-ternary
      similarHide: typeof hide === 'string' ? hide : hide ? 'copies' : 'off',
    },
  });
  expect(libraryView(context(true)).map((i) => i.path)).toEqual(['a', 'c']);
  expect(similarCount(context(false), item('a'))).toBe(4);
  expect(similarCount(context(true), item('a'))).toBe(2);
  // Only copies: still one item, with no number.
  expect(similarCount(context(false), item('c'))).toBe(2);
  expect(similarCount(context(true), item('c'))).toBe(1);
  // A server from before this says nothing about copies.
  expect(similarCount(context(true, indexSimilarSets(raw)), item('a'))).toBe(4);
});

test('files that look the same count once when matches are hidden', () => {
  // big, its re-saved copy, a smaller version, another picture, and an exact
  // copy of that one whose scan is of an older version of the file.
  const looks = indexSimilarSets({
    runAt: 1,
    threshold: 98,
    sets: [['big', 'resaved', 'small', 'other', 'other-copy']],
    copies: [[0, 1, 2, 3, 3]],
    matches: [[0, 0, 0, 3, 4]],
  });
  const context = (similarHide: string): any => ({
    libraryLoadId: 'matches',
    textFilter: '',
    library: ['big', 'resaved', 'small', 'other', 'other-copy'].map(item),
    settledQuery: { predicates: [] },
    similarSets: looks,
    settings: {
      filters: 'all',
      sortBy: 'name',
      groupSimilar: true,
      similarHide,
    },
  });
  expect(similarCount(context('off'), item('big'))).toBe(5);
  expect(similarCount(context('copies'), item('big'))).toBe(4);
  expect(similarCount(context('matches'), item('big'))).toBe(2);
  // An older server sends no matches: then hiding them hides the copies.
  const older = indexSimilarSets({
    runAt: 1,
    threshold: 98,
    sets: [['big', 'resaved', 'small', 'other', 'other-copy']],
    copies: [[0, 1, 2, 3, 3]],
  });
  expect(
    similarCount({ ...context('matches'), similarSets: older }, item('big'))
  ).toBe(4);
});

// A search finds some files of a set. The side bar of the item shows the
// others as well: the number says how many the bar holds, and how many of
// them the search found.
describe('a search that finds some of the files', () => {
  const context = (found: string[], similarHide: SimilarHideOption): any => ({
    libraryLoadId: `search ${found}`,
    textFilter: '',
    library: found.map(item),
    settledQuery: { predicates: [] },
    similarSets: sets,
    settings: {
      filters: 'all',
      sortBy: 'name',
      groupSimilar: true,
      similarHide,
    },
  });

  test('an item counts what its side bar holds, found by the search or not', () => {
    const c = (hide: SimilarHideOption) => context(['a2', 'b', 'b2'], hide);
    expect(libraryView(c('off')).map((i) => i.path)).toEqual(['a2']);
    (['off', 'copies', 'matches'] as const).forEach((hide) => {
      const bar = storedSimilar(sets, 'a2', hide);
      expect(similarCount(c(hide), item('a2'))).toBe(bar.length + 1);
    });
    expect(storedSimilar(sets, 'a2', 'off')).toEqual(['a', 'b', 'b2']);
    expect(storedSimilar(sets, 'a2', 'copies')).toEqual(['b']);
    // A file with no look-alikes has no number.
    expect(similarCount(c('off'), item('z'))).toBe(1);
    expect(storedSimilar(sets, 'z', 'matches')).toEqual([]);
  });

  test('and how many of them the search found', () => {
    const c = (hide: SimilarHideOption) => context(['a2', 'b', 'b2'], hide);
    expect(similarFound(c('off'), item('a2'))).toBe(3);
    expect(similarFound(c('copies'), item('a2'))).toBe(2);
    expect(similarLabel(4, 3)).toEqual({
      text: '3/4',
      title: '4 similar files, 3 of them in this list',
    });
    // b2 was found and b, which the bar shows for the two, was not.
    const one = context(['a2', 'b2'], 'copies');
    expect(similarCount(one, item('a2'))).toBe(2);
    expect(similarFound(one, item('a2'))).toBe(2);
    // The only file of its set that was found: the others are in its bar.
    const alone = context(['b2', 'c'], 'off');
    expect(libraryView(alone).map((i) => i.path)).toEqual(['b2', 'c']);
    expect(similarCount(alone, item('b2'))).toBe(4);
    expect(similarFound(alone, item('b2'))).toBe(1);
    expect(similarLabel(4, 1).text).toBe('1/4');
  });

  test('one number when the list has them all', () => {
    const whole = context(['a', 'a2', 'b', 'b2', 'c', 'c2'], 'off');
    expect(similarCount(whole, item('a'))).toBe(4);
    expect(similarFound(whole, item('a'))).toBe(4);
    expect(similarLabel(4, 4)).toEqual({ text: '4', title: '4 similar files' });
    // A mark inside a file is no item of look-alikes.
    const mark = { ...item('a'), timeStamp: 3 };
    expect(similarFound(whole, mark)).toBe(1);
    // Nothing is grouped in this order: every file is listed.
    const battle = {
      ...whole,
      settings: { ...whole.settings, sortBy: 'battle' },
    };
    expect(similarFound(battle, item('a'))).toBe(1);
  });
});

describe('withoutCopies', () => {
  const from = (of: Record<string, string>) => (p: string) => of[p];

  test('drops copies of the open file and of files before', () => {
    const of = from({ a: 'a', a2: 'a', b: 'b', b2: 'b' });
    expect(withoutCopies('a2', ['a', 'b', 'b2', 'z'], [of])).toEqual([
      'b',
      'z',
    ]);
    expect(withoutCopies('b2', ['a', 'a2', 'b', 'b2'], [of])).toEqual(['a']);
  });

  test('files nothing is known about all stay', () => {
    expect(withoutCopies('x', ['y', 'z'], [from({}), from({})])).toEqual([
      'y',
      'z',
    ]);
  });

  test('the stored sets and the lookup can each name a copy', () => {
    const stored = from({ open: 'p', p: 'p', q: 'q' });
    const near = from({ open: 'open', n: 'open', m: 'm', m2: 'm' });
    expect(
      withoutCopies('open', ['n', 'm', 'm2', 'p', 'q'], [stored, near])
    ).toEqual(['m', 'q']);
  });
});
