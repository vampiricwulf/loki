// useLineSuggestions — tags that finish the term being typed in the search
// line, and the one place that tells the line's parser which tags and
// categories exist.
import { useEffect, useMemo, useState } from 'react';
import { useSelector } from '@xstate/react';
import { useQuery } from '@tanstack/react-query';
import { invoke } from '../platform';
import { fold, type TermAt } from '../query/line';
import { setLineContext } from '../query/line-draft';
import {
  cancelTagSearches,
  indexTags,
  searchTags,
  type TagConcept,
} from '../search/tag-search-service';
import { TAG_SEARCH_DEBOUNCE_MS } from '../search/search-config';
import { loadTagsForScope, tagScopeQueryKey } from './useTagSearch';

export interface CategoryLite {
  label: string;
}

export async function loadCategories(): Promise<CategoryLite[]> {
  return ((await invoke('load-categories', [])) as CategoryLite[]) ?? [];
}
export const categoriesQueryKey = (initSessionId: string) =>
  ['taxonomy', 'categories', initSessionId] as const;

/** Every tag: the line can search them all, the auto tagger's included. */
export const loadLineTags = () => loadTagsForScope('all');
export const lineTagsQueryKey = (initSessionId: string) =>
  tagScopeQueryKey('all', initSessionId);

export interface LineSuggestion extends TagConcept {
  /** Where the typed words this tag completes begin in the line. */
  start: number;
}

const MAX_SUGGESTIONS = 200;
// A namespace filters the matches afterwards, so ask for more.
const MAX_IN_NAMESPACE = 5000;

const NONE: LineSuggestion[] = [];

export function useLineSuggestions(
  libraryService: any,
  active: TermAt | null,
  enabled: boolean
): {
  categories: CategoryLite[] | undefined;
  allTags: TagConcept[] | undefined;
  suggestions: LineSuggestion[];
  /** The suggestions belong to an earlier term; the next ones are coming. */
  stale: boolean;
  loading: boolean;
} {
  const initSessionId = useSelector(
    libraryService,
    (s: any) => s.context.initSessionId
  ) as string;
  const { data: categories } = useQuery<CategoryLite[], Error>(
    categoriesQueryKey(initSessionId),
    loadCategories,
    { enabled: !!initSessionId, staleTime: Infinity, cacheTime: Infinity }
  );
  const { data: tags, isFetching } = useQuery<TagConcept[], Error>(
    lineTagsQueryKey(initSessionId),
    loadLineTags,
    { enabled: enabled && !!initSessionId, staleTime: Infinity }
  );

  useEffect(() => {
    setLineContext(categories, tags);
  }, [categories, tags]);
  // The raw cached array, so every consumer shares one index of it.
  useEffect(() => {
    if (tags) indexTags(tags, 'all');
  }, [tags]);

  const [found, setFound] = useState<{
    for: TermAt | null;
    items: LineSuggestion[];
  }>({ for: null, items: NONE });

  useEffect(() => {
    if (!active) {
      setFound({ for: null, items: NONE });
      return undefined;
    }
    if (active.field) {
      setFound({ for: active, items: NONE });
      return undefined;
    }
    const inNamespace = (t: TagConcept) =>
      !active.namespace || t.category === active.namespace;
    // Several unquoted words may be the start of one tag ("long ha"), so each
    // reading is looked up, the longest first.
    const readings = [
      ...active.phrases.map((p) => ({ ...p, phrase: true })),
      { start: active.start, word: active.word, phrase: false },
    ];
    const results: (TagConcept[] | undefined)[] = readings.map(() => undefined);
    const merge = () => {
      if (results.some((r) => r === undefined)) return;
      const seen = new Set<string>();
      const items: LineSuggestion[] = [];
      readings.forEach(({ start, word, phrase }, i) => {
        (results[i] ?? []).forEach((t) => {
          if (seen.has(t.label) || !inNamespace(t)) return;
          if (phrase && !fold(t.label).includes(fold(word))) return;
          seen.add(t.label);
          items.push({ ...t, start });
        });
      });
      setFound({ for: active, items: items.slice(0, MAX_SUGGESTIONS) });
    };
    const callbacks = readings.map((_, i) => (items: TagConcept[]) => {
      results[i] = items;
      merge();
    });
    const timer = setTimeout(() => {
      readings.forEach(({ word }, i) =>
        searchTags(
          word,
          active.namespace ? MAX_IN_NAMESPACE : MAX_SUGGESTIONS,
          callbacks[i],
          'all'
        )
      );
    }, TAG_SEARCH_DEBOUNCE_MS);
    return () => {
      clearTimeout(timer);
      callbacks.forEach(cancelTagSearches);
    };
  }, [active, tags]);

  return useMemo(
    () => ({
      categories,
      allTags: tags,
      suggestions: active ? found.items : NONE,
      stale: found.for !== active,
      loading: tags === undefined && isFetching,
    }),
    [categories, active, found, tags, isFetching]
  );
}
