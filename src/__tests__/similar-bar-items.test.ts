import {
  barWindow,
  setSimilar,
  stepSimilar,
} from '../renderer/components/detail/similar-bar-items';

const item = (path: string) => ({ path, mtimeMs: 0 });

describe('the files of the bar', () => {
  test('a newly opened file starts with itself first', () => {
    expect(setSimilar(null, 'b', ['a', 'b', 'c'])).toEqual({
      opened: 'b',
      paths: ['b', 'a', 'c'],
      shown: null,
    });
  });

  test('a better order is taken over until the user has moved', () => {
    const v = setSimilar(null, 'b', ['a', 'c']);
    expect(setSimilar(v, 'b', ['c', 'd', 'a']).paths).toEqual([
      'b',
      'c',
      'd',
      'a',
    ]);
    const moved = stepSimilar(v, 1, item)!;
    expect(moved.shown).toEqual(item('a'));
    const later = setSimilar(moved, 'b', ['c', 'd', 'a']);
    expect(later.paths).toEqual(['b', 'a', 'c', 'd']);
    expect(later.shown).toBe(moved.shown);
  });

  test('a lower percentage drops files, but never the one on screen', () => {
    const moved = stepSimilar(setSimilar(null, 'b', ['a', 'c']), 1, item)!;
    expect(setSimilar(moved, 'b', []).paths).toEqual(['b', 'a']);
  });

  test('stops at both ends', () => {
    const v = setSimilar(null, 'b', ['a']);
    expect(stepSimilar(v, -1, item)).toBe(v);
    const end = stepSimilar(v, 1, item)!;
    expect(stepSimilar(end, 1, item)).toBe(end);
    expect(stepSimilar(end, -1, item)!.shown).toBeNull();
  });

  test('shows at most nine, around the current one', () => {
    const paths = Array.from({ length: 20 }, (_, i) => `${i}`);
    expect(barWindow(paths, 0, 9)).toEqual(paths.slice(0, 9));
    expect(barWindow(paths, 10, 9)).toEqual(paths.slice(6, 15));
    expect(barWindow(paths, 19, 9)).toEqual(paths.slice(11));
    expect(barWindow(paths.slice(0, 3), 1, 9)).toHaveLength(3);
  });
});
