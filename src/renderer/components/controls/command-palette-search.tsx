// CommandPaletteSearch — the unified query surface for the command palette.
//
// Renders the search line (QueryInput) plus an in-place type-ahead results
// surface. Picking a result finishes the term being typed; running the line
// drives the SAME query state, and shows the same text, as the taxonomy
// sidebar. Kept compact + scrollable to fit the floating palette.
//
// OPEN-LATENCY CONTRACT: the palette is the most frequently opened surface in
// the app, so this component's FIRST commit must stay cheap — chips + input and
// nothing else. Every data-bound piece (the shared tag index, the categories
// fetch, the suggestion sections and their per-category counts) lives in
// CommandPaletteResults, which mounts only once the palette has painted, or on
// the first keystroke if the user types before that. Nothing here may await, or
// subscribe to, library-sized data on mount.
import { useCallback, useEffect, useRef, useState } from 'react';
import { useSelector } from '@xstate/react';
import { closeSuggestions, discardDraft } from '../../query/line-draft';
import { getNextFilterMode } from '../../../settings';
import { useFilterHistory } from '../../hooks/useFilterHistory';
import { useAfterPaint } from '../../hooks/useAfterPaint';
import { useRowHighlight } from '../../hooks/useRowHighlight';
import { useSearchActivity } from '../../hooks/useSearchActivity';
import { useSearchLine } from '../../hooks/useSearchLine';
import SearchStatus from './search-status';
import QueryInput from '../query-input/QueryInput';
import CommandPaletteResults from './command-palette-results';
import type { SuggestionItem } from '../taxonomy/suggestion-sections';
import { markPalette } from '../../palette-trace';

interface CommandPaletteSearchProps {
  // InterpreterFrom<typeof libraryMachine>; typed loosely to match the rest of
  // command-palette.tsx which threads libraryService as `any`.
  libraryService: any;
  // The media item under the cursor; the apply-tag button assigns to its path.
  currentItem?: { path?: string } | null;
}

export default function CommandPaletteSearch({
  libraryService,
  currentItem,
}: CommandPaletteSearchProps) {
  const line = useSearchLine(libraryService);
  const filteringMode = useSelector(
    libraryService,
    (s: any) => s.context.settings.filteringMode
  );

  const currentPath = currentItem?.path;

  // The library search in flight (if any): drives the input's busy state and
  // the status row under it. Cheap selectors — fine for the open-latency
  // contract above.
  const search = useSearchActivity(libraryService);

  // Session filter-state history + base row, rendered as a section of the
  // results surface below (QueryHistorySection inside CommandPaletteResults).
  const filterHistory = useFilterHistory(libraryService);

  // Ordered rows reported up by the results engine, so one highlight can span
  // all of them.
  const [navItems, setNavItems] = useState<SuggestionItem[]>([]);
  const highlight = useRowHighlight(navItems, line.text);

  const typing = line.text.length > 0 && line.dirty;

  // Keep the search engine out of the commit that opens the palette: it mounts
  // in the task after the shell paints, or immediately if the user has already
  // started typing (a keystroke can't arrive before that first paint in
  // practice, but the palette must never swallow one if it does).
  const afterPaint = useAfterPaint();
  const engineMounted = afterPaint || typing;
  if (engineMounted) markPalette('engine-mounted');

  // Unrun text is shared with the sidebar; what was typed here goes when the
  // palette does, instead of lingering out of sight until the next tag click.
  const typedHere = useRef(false);
  useEffect(
    () => () => {
      if (typedHere.current) discardDraft();
    },
    []
  );

  // History rows carry an action (re-apply that filter state), every other row
  // finishes the term being typed.
  const takeItem = useCallback(
    (item: SuggestionItem) => {
      typedHere.current = true;
      highlight.clear();
      if (item.action) item.action();
      else if (item.predicate) line.take(item.predicate, item.start);
    },
    [highlight.clear, line.take]
  );

  return (
    <div className="commandPaletteSearch">
      <QueryInput
        autoFocus
        query={line.query}
        textValue={line.text}
        onTextChange={(text, caret) => {
          typedHere.current = true;
          line.onChange(text, caret);
        }}
        caret={line.caret}
        onCaretChange={line.onCaretChange}
        onSubmit={line.submit}
        dirty={line.dirty}
        notices={line.notices}
        filteringMode={filteringMode}
        onCycleFilterMode={() =>
          libraryService.send({
            type: 'CHANGE_SETTING',
            data: { filteringMode: getNextFilterMode(filteringMode) },
          })
        }
        onRemovePredicate={(key) =>
          libraryService.send({ type: 'REMOVE_PREDICATE', data: { key } })
        }
        onToggleExclude={(key) =>
          libraryService.send({ type: 'TOGGLE_EXCLUDE', data: { key } })
        }
        onWidenPredicate={(key) =>
          libraryService.send({ type: 'WIDEN_PREDICATE', data: { key } })
        }
        onUpdatePredicateBlend={(key, patch) =>
          libraryService.send({
            type: 'UPDATE_PREDICATE_BLEND',
            data: { key, patch },
          })
        }
        onAddBlendNode={(key, node) =>
          libraryService.send({ type: 'ADD_BLEND_NODE', data: { key, node } })
        }
        onRemoveBlendNode={(key, index) =>
          libraryService.send({
            type: 'REMOVE_BLEND_NODE',
            data: { key, index },
          })
        }
        onUpdateBlendNode={(key, index, patch) =>
          libraryService.send({
            type: 'UPDATE_BLEND_NODE',
            data: { key, index, patch },
          })
        }
        onSetBlendMode={(key, mode) =>
          libraryService.send({
            type: 'SET_BLEND_MODE',
            data: { key, mode },
          })
        }
        onClearText={line.clearText}
        onClearAll={line.clearAll}
        canSearchByMeaning={line.visualSearchAvailable}
        busy={search.busy}
        busyKind={search.description?.kind}
        pendingKeys={search.pendingKeys}
        onCancelBusy={search.cancel}
        resultNavCount={navItems.length}
        resultHighlighted={!!highlight.highlighted}
        onResultNavMove={highlight.move}
        onResultNavSubmit={() => {
          if (highlight.highlighted) takeItem(highlight.highlighted);
        }}
        onEscape={() => {
          if (line.active) closeSuggestions();
          else libraryService.send('HIDE_COMMAND_PALETTE');
        }}
      />

      {search.busy && <SearchStatus activity={search} />}

      {line.meaning && (
        <div className="commandPaletteMeaningHint">
          {line.dirty ? (
            <>
              Press <kbd>↵</kbd> to search images by meaning:{' '}
              <span className="meaning-hint-query">“{line.text.trim()}”</span>
            </>
          ) : (
            <>✨ Search by meaning — describe what an image looks like, then press <kbd>↵</kbd></>
          )}
        </div>
      )}

      {engineMounted && (
        <CommandPaletteResults
          active={line.active}
          libraryService={libraryService}
          currentPath={currentPath}
          highlightedKey={highlight.highlighted?.key ?? null}
          onNavItemsChange={setNavItems}
          onTake={takeItem}
          historyActive={!line.meaning}
          query={line.query}
          history={filterHistory.history}
          onApplyHistory={filterHistory.onApplyHistory}
          baseLabel={filterHistory.baseLabel}
          baseCount={filterHistory.baseCount}
          onApplyBase={filterHistory.onApplyBase}
        />
      )}
    </div>
  );
}
