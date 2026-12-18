import type { Item } from '../../state';

/** The files similar to the open one, and which of them is on screen. */
export type SimilarView = {
  /** The library item the files are similar to. */
  opened: string;
  /** `opened` first, then the others, best first. */
  paths: string[];
  /** The other file shown in its place; null while it is `opened` itself. */
  shown: Item | null;
};

/**
 * The bar for `opened` with the files found so far. Until the user has moved
 * in it the given order counts; after that nothing may change place, so new
 * files go to the end.
 */
export function setSimilar(
  view: SimilarView | null,
  opened: string,
  found: string[]
): SimilarView {
  const all = [opened, ...found.filter((p) => p !== opened)];
  const shown = view?.opened === opened ? view.shown : null;
  if (!view || !shown) return { opened, paths: all, shown: null };
  const wanted = new Set(all);
  const kept = view.paths.filter((p) => wanted.has(p) || p === shown.path);
  const there = new Set(kept);
  return {
    opened,
    paths: [...kept, ...all.filter((p) => !there.has(p))],
    shown,
  };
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
