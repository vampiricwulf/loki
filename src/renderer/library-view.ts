import path from 'path-browserify';
import type { FilterOption, Settings, SortByOption } from 'settings';
import {
  SimilarView,
  storedSimilar,
} from './components/detail/similar-bar-items';
import { hasSimilarity } from './components/controls/context-query';
import filter from './filter';
import { findPathIndex } from './library-cursor';
import type { Query } from './query/types';
import { Collapsed, collapseSimilar, SimilarSets } from './similar-sets';
import type { Item } from './state';

// The list on screen and the item in it, for everything that shows or acts on
// them. Only this file calls filter() directly (library-view.test.ts checks).

/** What the list is made from: the state machine's context, or parts of it. */
export type ViewContext = {
  libraryLoadId: string;
  textFilter: string;
  library: Item[];
  settings: {
    filters: FilterOption;
    sortBy: SortByOption;
    groupSimilar?: boolean;
    similarHide?: Settings['similarHide'];
  };
  /** The search the library came from. */
  settledQuery?: Query;
  similarSets?: SimilarSets | null;
};

/**
 * Every file of the library that passes the media type filter, sorted. Look-
 * alikes hidden behind another item are in here: this is what an action on
 * the whole list works on.
 */
export function fullView(context: ViewContext): Item[] {
  return filter(
    context.libraryLoadId,
    context.textFilter,
    context.library,
    context.settings.filters,
    context.settings.sortBy
  );
}

// Lists made to compare files side by side, and the half-loaded folder, whose
// cursor counts on files only being added at the end.
const UNGROUPED_SORTS: SortByOption[] = ['battle', 'similarity', 'stream'];

/** Whether look-alikes are listed as one item right now. */
export function groupsSimilar(context: ViewContext): boolean {
  const predicates = context.settledQuery?.predicates ?? [];
  return (
    !!context.settings.groupSimilar &&
    !!context.similarSets?.sets.length &&
    !UNGROUPED_SORTS.includes(context.settings.sortBy) &&
    !hasSimilarity(predicates) &&
    !predicates.some((p) => p.type === 'dupe' && p.value && !p.exclude)
  );
}

// One entry, like filter()'s own cache: everything on screen asks for the
// same list.
let last: { list: Item[]; sets: SimilarSets; result: Collapsed } | null = null;

function collapsed(context: ViewContext): Collapsed | null {
  const sets = context.similarSets;
  if (!sets || !groupsSimilar(context)) return null;
  const list = fullView(context);
  if (!last || last.list !== list || last.sets !== sets) {
    last = { list, sets, result: collapseSimilar(list, sets) };
  }
  return last.result;
}

/** The library as listed, with one item for each set of look-alikes. */
export function libraryView(context: ViewContext): Item[] {
  return collapsed(context)?.items ?? fullView(context);
}

// The numbers found so far. Every list item on screen asks for its own
// whenever anything changes.
const numbers = new WeakMap<object, Map<string, number>>();
const numberOf = (of: object, key: string, count: () => number): number => {
  let found = numbers.get(of);
  if (!found) {
    found = new Map();
    numbers.set(of, found);
  }
  let number = found.get(key);
  if (number === undefined) {
    number = count();
    found.set(key, number);
  }
  return number;
};

/**
 * The number on `item`: the files its side bar holds from the stored sets,
 * itself among them, so without the copies and matches that are hidden.
 *
 * A search can find only some of them. The others count too: the bar shows
 * them all the same, and a number of the files found alone would disagree
 * with it. `similarFound` is that number. What the bar's own lookup adds is
 * not known here.
 */
export function similarCount(context: ViewContext, item: Item): number {
  const sets = context.similarSets;
  if (item.timeStamp || !sets || !groupsSimilar(context)) return 1;
  const hide = context.settings.similarHide ?? 'off';
  return numberOf(
    sets,
    `${hide} ${item.path}`,
    () => storedSimilar(sets, item.path, hide).length + 1
  );
}

/** How many of the files `similarCount` counts are in the list. */
export function similarFound(context: ViewContext, item: Item): number {
  const sets = context.similarSets;
  const view = collapsed(context);
  if (item.timeStamp || !sets || !view) return 1;
  const hide = context.settings.similarHide ?? 'off';
  const { found } = view;
  return numberOf(
    view,
    `${hide} ${item.path}`,
    () => storedSimilar(sets, item.path, hide, (p) => found.has(p)).length + 1
  );
}

/** The number as a list item shows it: "14", or "4/14" in a list with 4 of them. */
export function similarLabel(
  all: number,
  found: number
): { text: string; title: string } {
  const title = `${all} similar files`;
  return found < all
    ? {
        text: `${found}/${all}`,
        title: `${title}, ${found} of them in this list`,
      }
    : { text: `${all}`, title };
}

/** "40 items (312 files)", or "40 items" when none of them hides a file. */
export function viewSize(context: ViewContext): string {
  const listed = libraryView(context).length;
  const files = fullView(context).length;
  const items = `${listed} item${listed === 1 ? '' : 's'}`;
  return files > listed ? `${items} (${files} files)` : items;
}

type CursorContext = ViewContext & {
  cursor: number;
  similarView?: SimilarView | null;
  /** Whether a large picture is open, which can show a look-alike. */
  pictureOpen?: boolean;
};

/** The listed item the cursor is on. */
export function listedItem(context: CursorContext): Item | undefined {
  return libraryView(context)?.[context.cursor];
}

/**
 * The look-alike shown in place of the listed item, if there is one. Without a
 * large picture nothing shows it, and it must not be what Delete acts on.
 */
export function shownSimilar(context: CursorContext): Item | null {
  const view = context.similarView;
  if (!view?.shown || !context.pictureOpen) return null;
  return listedItem(context)?.path === view.opened ? view.shown : null;
}

/**
 * The file on screen: the listed item, or the one of its look-alikes the user
 * moved to. Everything that acts on the current file acts on this one.
 */
export function currentItem(context: CursorContext): Item | undefined {
  return shownSimilar(context) ?? listedItem(context);
}

/**
 * Where a file is listed, or the item it is behind, or for a file that isn't
 * in the list the item that stands for its set; else -1.
 */
export function viewIndexOf(
  context: ViewContext,
  target: string | undefined | null
): number {
  const view = libraryView(context);
  const index = findPathIndex(view ?? [], target, path.normalize);
  if (index !== -1 || !target || !groupsSimilar(context)) return index;
  const front = collapsed(context)?.behind.get(target);
  if (front !== undefined)
    return view.findIndex((item) => !item.timeStamp && item.path === front);
  const byPath = context.similarSets?.byPath;
  const set = byPath?.get(target)?.set;
  if (set === undefined) return -1;
  return view.findIndex(
    (item) => !item.timeStamp && byPath?.get(item.path)?.set === set
  );
}
