import type { SimilarHideOption } from 'settings';
import { lookAlikes, SimilarSets } from '../../similar-sets';
import type { Item } from '../../state';

/** The files similar to the open one, and which of them is on screen. */
export type SimilarView = {
  /** The library item the files are similar to. */
  opened: string;
  /** `opened` first, then the others, best first. */
  paths: string[];
  /** The other file shown in its place; null while it is `opened` itself. */
  shown: Item | null;
  /**
   * How censored the live lookup said files are, 0 to 2, by path. It knows
   * files the stored sets don't, and their tags as they are now.
   */
  censored?: Record<string, number>;
};

/**
 * The bar for `opened` with the files found so far. Until the user has moved
 * in it the given order counts; after that nothing may change place, so new
 * files go to the end. What was said of how censored its files are stays:
 * the stored set is sent again without it.
 */
export function setSimilar(
  view: SimilarView | null,
  opened: string,
  found: string[],
  levels?: Record<string, number>
): SimilarView {
  const all = [opened, ...found.filter((p) => p !== opened)];
  const same = view?.opened === opened ? view : null;
  const shown = same?.shown ?? null;
  const censored =
    same?.censored || levels ? { ...same?.censored, ...levels } : undefined;
  if (!view || !shown) return { opened, paths: all, shown: null, censored };
  const wanted = new Set(all);
  const kept = view.paths.filter((p) => wanted.has(p) || p === shown.path);
  const there = new Set(kept);
  return {
    opened,
    paths: [...kept, ...all.filter((p) => !there.has(p))],
    shown,
    censored,
  };
}

/**
 * `paths` without `opened` and without exact copies of it or of one before.
 * Each of `firstOf` gives the first copy of a file it knows; the stored sets
 * and the live lookup may name different ones.
 */
export function withoutCopies(
  opened: string,
  paths: string[],
  firstOf: ((path: string) => string | undefined)[]
): string[] {
  const seen = firstOf.map(() => new Set<string>());
  return [opened, ...paths.filter((p) => p !== opened)]
    .filter((p) => {
      const firsts = firstOf.map((of) => of(p));
      const copy = firsts.some((f, i) => f !== undefined && seen[i].has(f));
      firsts.forEach((f, i) => f !== undefined && seen[i].add(f));
      return !copy;
    })
    .slice(1);
}

/**
 * The file of its set that `path` is hidden as a copy of, or as looking the
 * same as when `hide` says matches go too. None for a file in no set.
 */
export function firstInSet(
  sets: SimilarSets | null,
  path: string,
  hide: SimilarHideOption
): string | undefined {
  const at = sets?.byPath.get(path);
  return at && sets?.sets[at.set][hide === 'matches' ? at.match : at.first];
}

/**
 * What the bar of `opened` holds from the stored sets, `opened` left out:
 * the files of its set and those stored as looking like it elsewhere,
 * without the copies and matches that `hide` hides. The number on a list
 * item is one more than these.
 *
 * With `among`, what it would hold of those files alone: a list item says
 * how many of the bar's files its list has.
 */
export function storedSimilar(
  sets: SimilarSets,
  opened: string,
  hide: SimilarHideOption,
  among?: (path: string) => boolean
): string[] {
  const paths = lookAlikes(sets, opened).filter(
    (p) => p !== opened && (!among || among(p))
  );
  return hide === 'off'
    ? paths
    : withoutCopies(opened, paths, [(p) => firstInSet(sets, p, hide)]);
}

export function showSimilar(
  view: SimilarView | null,
  path: string,
  itemOf: (path: string) => Item
): SimilarView | null {
  if (!view || !view.paths.includes(path)) return view;
  return { ...view, shown: path === view.opened ? null : itemOf(path) };
}

/** One file up or down; the ends are the ends. */
export function stepSimilar(
  view: SimilarView | null,
  delta: number,
  itemOf: (path: string) => Item
): SimilarView | null {
  if (!view) return view;
  const at = view.paths.indexOf(view.shown?.path ?? view.opened);
  const next = view.paths[at + delta];
  return next === undefined ? view : showSimilar(view, next, itemOf);
}

/** The at most `max` paths to draw, the current one in the middle. */
export function barWindow(paths: string[], at: number, max: number): string[] {
  const start = Math.max(
    0,
    Math.min(at - Math.floor(max / 2), paths.length - max)
  );
  return paths.slice(start, start + max);
}
