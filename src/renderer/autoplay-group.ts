import { groupsSimilar, listedItem } from './library-view';
import { censorLevel } from './similar-sets';

type Context = Parameters<typeof listedItem>[0] & {
  settings: { autoPlaySkipCensored?: boolean };
};

/** The files autoplay shows in place of the listed picture. */
export type AutoPlayGroup = {
  /** The listed picture first, then its look-alikes as the side bar has them. */
  paths: string[];
  /** Which of them is on screen. */
  at: number;
};

/**
 * The side bar's files, while the list has look-alikes as one item: autoplay
 * would pass those behind an item by, so it plays them where the item is.
 * None where each has its own place in the list, which autoplay comes to
 * anyway, and none without a side bar on screen.
 *
 * A set's least censored file stands for it, so a picture that is not
 * censored can have censored versions of itself behind it: those are left
 * out, unless the setting says to play them. A picture that is censored
 * itself plays all of them. A file whose level nobody said stays in.
 */
export function autoPlayGroup(context: Context): AutoPlayGroup | null {
  const view = context.similarView;
  if (
    !view ||
    !context.pictureOpen ||
    view.opened !== listedItem(context)?.path ||
    !groupsSimilar(context)
  )
    return null;
  // The live lookup knows the tags as they are now, and files in no set.
  const level = (path: string) =>
    view.censored?.[path] ?? censorLevel(context.similarSets, path);
  const played =
    context.settings.autoPlaySkipCensored !== false && level(view.opened) === 0
      ? view.paths.map((path, i) => i === 0 || !((level(path) ?? 0) > 0))
      : view.paths.map(() => true);
  const paths = view.paths.filter((_, i) => played[i]);
  if (paths.length < 2) return null;
  // From a file that is not played, on with the one after it.
  const shown = view.paths.indexOf(view.shown?.path ?? view.opened);
  const before = played.slice(0, shown + 1).filter(Boolean).length;
  return { paths, at: Math.max(0, before - 1) };
}
