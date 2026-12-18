import type { FilterOption, SortByOption } from 'settings';
import filter from './filter';
import type { Item } from './state';

// The list on screen and the item in it, for everything that shows or acts on
// them. Only this file calls filter() directly (library-view.test.ts checks).

/** What the list is made from: the state machine's context, or parts of it. */
export type ViewContext = {
  libraryLoadId: string;
  textFilter: string;
  library: Item[];
  settings: { filters: FilterOption; sortBy: SortByOption };
};

/** The library as listed: filtered by media type and sorted. */
export function libraryView(context: ViewContext): Item[] {
  return filter(
    context.libraryLoadId,
    context.textFilter,
    context.library,
    context.settings.filters,
    context.settings.sortBy
  );
}

/** The listed item the cursor is on. */
export function currentItem(
  context: ViewContext & { cursor: number }
): Item | undefined {
  return libraryView(context)?.[context.cursor];
}
