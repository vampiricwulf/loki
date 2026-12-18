// CommandPaletteResults — the command palette's type-ahead ENGINE.
//
// Everything data-bound behind the palette's search input lives here: the
// shared tag-index lookup (useLineSuggestions), the categories fetch, and the
// suggestion sections. It is deliberately a separate component from
// CommandPaletteSearch so the palette can mount it LATE: opening the palette
// renders the shell + input in the first commit, and this subtree — with its
// query subscriptions, effects and IPC — mounts in the task after that paint
// (or immediately on the first keystroke, whichever comes first). See
// useAfterPaint.
//
// It reports its ordered, navigable rows up to the parent (tags first, then the
// suggestion rows) so the parent can own the keyboard highlight across both
// groups while the results themselves stay down here.
import { useEffect, useMemo, useState } from 'react';
import { useSelector } from '@xstate/react';
import { useQueryClient } from '@tanstack/react-query';
import type { Query } from '../../query/types';
import type { TermAt } from '../../query/line';
import type { QueryHistoryEntry } from '../../query/history';
import QueryHistorySection from '../query-input/query-history-section';
import { invoke } from '../../platform';
import {
  useLineSuggestions,
  type LineSuggestion,
} from '../../hooks/useLineSuggestions';
import { isWarm } from '../../search/tag-search-service';
import { markPalette, endPaletteOpen } from '../../palette-trace';
import SuggestionSections from '../taxonomy/suggestion-sections';
import type { SuggestionItem } from '../taxonomy/suggestion-sections';

// Compact cap for the palette's Tags section — the sidebar shows far more, but
// the floating palette is tight on space.
const PALETTE_TAG_CAP = 12;

const NO_ITEMS: SuggestionItem[] = [];

interface CommandPaletteResultsProps {
  // The term being typed; null → no suggestions, the engine only warms (the
  // hooks still run).
  active: TermAt | null;
  libraryService: any;
  // Path of the media item under the cursor; the apply-tag button targets it.
  currentPath?: string;
  // Keyboard highlight, owned by the parent so it can span all the rows.
  highlightedKey: string | null;
  // Report the ordered navigable rows (tags first, then suggestions).
  onNavItemsChange: (items: SuggestionItem[]) => void;
  onTake: (item: SuggestionItem) => void;
  // Session filter-state history, shown as one more section of this results
  // surface (below the type-ahead rows; alone when nothing is typed yet). See
  // QueryHistorySection. `historyActive` is false while "search by meaning"
  // is on — the section is irrelevant to semantic search, like the rest.
  historyActive: boolean;
  query: Query;
  history: QueryHistoryEntry[];
  onApplyHistory: (entry: QueryHistoryEntry) => void;
  baseLabel: string;
  baseCount?: number;
  onApplyBase: () => void;
}

export default function CommandPaletteResults({
  active,
  libraryService,
  currentPath,
  highlightedKey,
  onNavItemsChange,
  onTake,
  historyActive,
  query,
  history,
  onApplyHistory,
  baseLabel,
  baseCount,
  onApplyBase,
}: CommandPaletteResultsProps) {
  const queryClient = useQueryClient();
  const applyTagPreview = useSelector(
    libraryService,
    (s: any) => s.context.settings.applyTagPreview
  );

  const { categories, suggestions, stale } = useLineSuggestions(
    libraryService,
    active,
    true
  );

  // The palette is "ready entirely" once its engine has its data: the
  // categories list resolved and the fuzzy index for this scope is built. Both
  // are one-time per session, which is exactly why the FIRST open is the slow
  // one — see ../../palette-trace.
  useEffect(() => {
    markPalette('results-mounted');
  }, []);
  useEffect(() => {
    if (categories) markPalette('categories-ready');
  }, [categories]);
  useEffect(() => {
    if (!categories) return;
    // Whether the fuzzy index for this scope already exists. It is normally
    // warmed at startup, so on a healthy session this is true before the user
    // ever right-clicks; if it is false here, the first keystroke will pay for
    // the fetch + index build and THAT is the lag being felt.
    if (isWarm()) markPalette('index-warm');
    markPalette('data-ready');
    endPaletteOpen(isWarm() ? 'ready' : 'ready-index-cold');
  }, [categories]);

  // Apply a tag to the current media item (an assignment) — distinct from
  // clicking the row, which puts the tag in the search line.
  const applyTagToCurrent = async (t: LineSuggestion) => {
    if (!currentPath) return;
    try {
      await invoke('create-assignment', [
        [currentPath],
        t.label,
        t.category,
        null,
        applyTagPreview,
      ]);
      queryClient.invalidateQueries({ queryKey: ['metadata'] });
      queryClient.invalidateQueries({ queryKey: ['taxonomy', 'tag', t.label] });
      queryClient.invalidateQueries({ queryKey: ['tags-by-path'] });
      if (applyTagPreview) {
        // Tag cards read the preview bundled in these lists.
        queryClient.invalidateQueries({
          queryKey: ['taxonomy', 'category-tags', t.category],
        });
        queryClient.invalidateQueries({ queryKey: ['taxonomy', 'all-tags'] });
      }
      libraryService.send({
        type: 'ADD_TOAST',
        data: {
          type: 'success',
          title: `Applied "${t.label}"`,
          message: currentPath.split(/[\\/]/).pop(),
          durationMs: 2000,
        },
      });
    } catch (err) {
      libraryService.send({
        type: 'ADD_TOAST',
        data: {
          type: 'error',
          title: 'Tag failed',
          message: err instanceof Error ? err.message : 'Could not apply tag',
        },
      });
    }
  };

  // Ordered suggestion rows reported up by SuggestionSections, and history
  // rows reported up by QueryHistorySection.
  const [suggestionItems, setSuggestionItems] = useState<SuggestionItem[]>(NO_ITEMS);
  const [historyItems, setHistoryItems] = useState<SuggestionItem[]>(NO_ITEMS);

  // The full, ordered set the keyboard moves through: the suggestion rows,
  // then the session-filter history rows.
  const navItems: SuggestionItem[] = useMemo(
    () => [
      ...(active ? suggestionItems : NO_ITEMS),
      ...(historyActive ? historyItems : NO_ITEMS),
    ],
    [active, suggestionItems, historyActive, historyItems]
  );

  useEffect(() => {
    onNavItemsChange(navItems);
  }, [navItems, onNavItemsChange]);

  // The parent's highlight must not outlive this subtree — it unmounts as soon
  // as the palette closes, and a stale count would keep the input in
  // result-navigation mode.
  useEffect(
    () => () => {
      onNavItemsChange([]);
    },
    [onNavItemsChange]
  );

  // Warming only ("search by meaning" is on): the hooks above still run —
  // priming the categories cache and the shared tag index — but there is
  // nothing to draw. With history active the surface always renders: the
  // session-filter section shows on its own before anything is typed.
  if (!active && !historyActive) return null;

  return (
    <div className="commandPaletteSearchResults">
      {active && (
        <SuggestionSections
          active={active}
          tags={suggestions}
          tagCap={PALETTE_TAG_CAP}
          stale={stale}
          categories={categories ?? []}
          onTake={onTake}
          onItemsChange={setSuggestionItems}
          highlightedKey={highlightedKey}
          onApplyTag={currentPath ? applyTagToCurrent : undefined}
        />
      )}

      {historyActive && (
        <QueryHistorySection
          // Collapsed by default: the floating palette is tight on vertical
          // space, and the history is a secondary surface here.
          collapsible
          query={query}
          text={active?.word ?? ''}
          history={history}
          onApplyHistory={onApplyHistory}
          baseLabel={baseLabel}
          baseCount={baseCount}
          onApplyBase={onApplyBase}
          highlightedKey={highlightedKey}
          onItemsChange={setHistoryItems}
        />
      )}
    </div>
  );
}
