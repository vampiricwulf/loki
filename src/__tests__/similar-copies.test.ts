import { withoutCopies } from '../renderer/components/detail/similar-bar-items';
import { libraryView, similarCount } from '../renderer/library-view';
import { collapseSimilar, indexSimilarSets } from '../renderer/similar-sets';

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
  const context = (similarHideCopies: boolean, similarSets = sets): any => ({
    libraryLoadId: 'copies',
    textFilter: '',
    library,
    settledQuery: { predicates: [] },
    similarSets,
    settings: {
      filters: 'all',
      sortBy: 'name',
      groupSimilar: true,
      similarHideCopies,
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

test('only listed files count', () => {
  const { counts, distinct } = collapseSimilar(
    ['a2', 'b', 'b2'].map(item),
    sets
  );
  expect([...counts]).toEqual([['a2', 3]]);
  expect([...distinct]).toEqual([['a2', 2]]);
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
