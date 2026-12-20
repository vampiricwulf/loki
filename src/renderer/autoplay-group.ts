import { groupsSimilar, listedItem } from './library-view';

type Context = Parameters<typeof listedItem>[0];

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
 */
export function autoPlayGroup(context: Context): AutoPlayGroup | null {
  const view = context.similarView;
  if (
    !view ||
    !context.pictureOpen ||
    view.paths.length < 2 ||
    view.opened !== listedItem(context)?.path ||
    !groupsSimilar(context)
  )
    return null;
  const at = view.paths.indexOf(view.shown?.path ?? view.opened);
  return { paths: view.paths, at: Math.max(0, at) };
}
