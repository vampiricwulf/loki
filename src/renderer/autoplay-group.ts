import {
  currentItem,
  groupsSimilar,
  libraryView,
  listedItem,
} from './library-view';
import type { Ahead } from './prefetch';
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

type NextContext = Context & {
  settings: {
    autoPlay?: boolean;
    autoPlayPrefetch?: boolean;
    battleMode?: boolean;
    comicMode?: boolean;
  };
};

/**
 * The files autoplay may show next, soonest first, for loading them ahead: the
 * next file of the group being played, which goes round, and the next item of
 * the list, which it moves on to once the group has had its passes. Never the
 * file on screen, and none where a pair is compared.
 */
export function autoPlayNext(context: NextContext): Ahead[] {
  const { settings } = context;
  if (
    !settings.autoPlay ||
    settings.autoPlayPrefetch === false ||
    settings.battleMode
  ) {
    return [];
  }
  const next: Ahead[] = [];
  const group = autoPlayGroup(context);
  if (group) {
    next.push({ path: group.paths[(group.at + 1) % group.paths.length] });
  }
  const view = libraryView(context);
  // Two pages are on screen in comic mode, so the next page already is: the
  // one that comes into view is the page after it.
  const step = settings.comicMode ? 2 : 1;
  const item = view.length ? view[(context.cursor + step) % view.length] : null;
  if (item) next.push(item);
  const shown = currentItem(context)?.path;
  return next.filter(
    (file, i) =>
      file.path !== shown && next.findIndex((f) => f.path === file.path) === i
  );
}
