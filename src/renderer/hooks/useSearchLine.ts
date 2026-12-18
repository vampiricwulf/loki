// useSearchLine — the search line as its two hosts (command palette, taxonomy
// sidebar) see it: what to show in the box, what is being typed, and running it.
//
// Cheap on purpose: the palette renders it in the commit that opens it. The
// library-sized data lives in useLineSuggestions.
import { useCallback, useMemo, useState, useSyncExternalStore } from 'react';
import { useSelector } from '@xstate/react';
import { useQueryClient } from '@tanstack/react-query';
import type { Predicate, Query } from '../query/types';
import { parseLine, termAt } from '../query/line';
import {
  closeSuggestions,
  discardDraft,
  editLine,
  getDraft,
  getLineContext,
  moveCaret,
  queryFromLine,
  setLineContext,
  shownLine,
  subscribeLine,
  takeSuggestion,
} from '../query/line-draft';
import { useMeaningMode } from './useMeaningMode';
import useVisualSearchAvailable from './useVisualSearchAvailable';
import {
  categoriesQueryKey,
  lineTagsQueryKey,
  loadCategories,
  loadLineTags,
} from './useLineSuggestions';

export function useSearchLine(libraryService: any) {
  const query = useSelector(
    libraryService,
    (s: any) => s.context.query
  ) as Query;
  const initSessionId = useSelector(
    libraryService,
    (s: any) => s.context.initSessionId
  ) as string;
  const authToken = useSelector(
    libraryService,
    (s: any) => s.context.authToken
  );
  const queryClient = useQueryClient();

  const draft = useSyncExternalStore(subscribeLine, getDraft);
  const context = useSyncExternalStore(subscribeLine, getLineContext);
  // `draft` is what shownLine reads.
  const line = useMemo(() => shownLine(query), [query, draft]);

  // "Search by meaning": the box takes a description instead, and the line
  // waits. Vector search needs a reachable, logged-in media server; without
  // one the toggle is hidden and the mode has no effect.
  const { meaningMode } = useMeaningMode();
  const visualSearchAvailable = useVisualSearchAvailable(authToken);
  const meaning = meaningMode && visualSearchAvailable;
  const [description, setDescription] = useState('');

  // The tag being typed, while the suggestions are open.
  const active = useMemo(
    () =>
      line.open && !meaning ? termAt(line.text, line.caret, context) : null,
    [line, meaning, context]
  );

  const notices = useMemo(
    () => (line.open || meaning ? [] : parseLine(line.text, context).notices),
    [line, meaning, context]
  );

  const onChange = useCallback(
    (text: string, caret: number) => {
      if (meaning) setDescription(text);
      else editLine(query, text, caret);
    },
    [meaning, query]
  );
  const onCaretChange = useCallback(
    (caret: number) => {
      if (!meaning) moveCaret(query, caret);
    },
    [meaning, query]
  );

  const run = useCallback(async () => {
    closeSuggestions();
    const typed = getDraft();
    if (!getLineContext().ready && line.text.trim()) {
      // Namespaces and exact tags can't be told from plain words before the
      // categories and tags are known. Normally both are there long before.
      try {
        const [categories, tags] = await Promise.all([
          queryClient.fetchQuery({
            queryKey: categoriesQueryKey(initSessionId),
            queryFn: loadCategories,
            staleTime: Infinity,
          }),
          queryClient.fetchQuery({
            queryKey: lineTagsQueryKey(initSessionId),
            queryFn: loadLineTags,
            staleTime: Infinity,
          }),
        ]);
        setLineContext(categories, tags);
      } catch {
        // Search with what is known.
      }
      // Edited, or run again, in the meantime: that one counts.
      if (getDraft() !== typed) return;
    }
    const next = queryFromLine(line.text, query);
    if (next.predicates.length === 0 && query.predicates.length === 0) {
      // No search before or after: running it would only reload the folder.
      discardDraft();
      return;
    }
    libraryService.send({ type: 'APPLY_QUERY_STATE', data: next });
    // Nothing will load that could settle an empty line.
    if (next.predicates.length === 0) discardDraft();
  }, [line.text, query, initSessionId, queryClient, libraryService]);

  const submit = useCallback(() => {
    if (!meaning) {
      run();
      return;
    }
    const value = description.trim();
    if (!value) return;
    libraryService.send({
      type: 'ADD_PREDICATE',
      data: {
        predicate: { type: 'visual', value, exclude: false },
        keepLine: true,
      },
    });
    setDescription('');
  }, [meaning, run, description, libraryService]);

  const take = useCallback(
    (predicate: Predicate, start?: number) =>
      takeSuggestion(query, predicate, start),
    [query]
  );

  const clearText = useCallback(() => {
    setDescription('');
    discardDraft();
  }, []);
  const clearAll = useCallback(() => {
    clearText();
    libraryService.send({ type: 'CLEAR_QUERY' });
  }, [clearText, libraryService]);

  return {
    query,
    meaning,
    visualSearchAvailable,
    /** What the box shows. */
    text: meaning ? description : line.text,
    caret: meaning ? undefined : line.caret,
    dirty: meaning ? !!description.trim() : line.dirty,
    active,
    notices,
    onChange,
    onCaretChange,
    submit,
    take,
    clearText,
    clearAll,
  };
}
