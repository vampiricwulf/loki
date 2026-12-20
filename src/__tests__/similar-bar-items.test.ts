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

  test('keeps how censored its files are told to be', () => {
    const stored = setSimilar(null, 'b', ['a']);
    expect(stored.censored).toBeUndefined();
    const looked = setSimilar(stored, 'b', ['a', 'c'], { b: 0, c: 2 });
    expect(looked.censored).toEqual({ b: 0, c: 2 });
    // The stored set is sent again when the sets load; it says no levels.
    expect(setSimilar(looked, 'b', ['a']).censored).toEqual({ b: 0, c: 2 });
    expect(setSimilar(looked, 'b', ['a'], { c: 1 }).censored).toEqual({
      b: 0,
      c: 1,
    });
    // Another file: what was told about the last one's is of no use.
    expect(setSimilar(looked, 'x', ['c']).censored).toBeUndefined();
    expect(setSimilar(looked, 'x', ['c'], { x: 1 }).censored).toEqual({ x: 1 });
    // After the user moved in the bar it is kept as well.
    const moved = stepSimilar(looked, 1, item)!;
    expect(setSimilar(moved, 'b', ['a', 'c']).censored).toEqual({ b: 0, c: 2 });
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
