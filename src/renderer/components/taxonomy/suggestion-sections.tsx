import React, { useEffect, useRef, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { debounce } from 'lodash';
import { invoke } from '../../platform';
import type { Predicate } from '../../query/types';
import type { TermAt } from '../../query/line';
import type {
  CategoryLite,
  LineSuggestion,
} from '../../hooks/useLineSuggestions';
import { displayTagLabel } from '../../tag-display';
import TagPlusIcon from '../icons/tag-plus-icon';
import { SEARCH_DEBOUNCE_MS } from '../../search/search-config';
import './taxonomy.css';

// One navigable suggestion row: a stable key (unique across the whole results
// surface) plus what choosing it does — either the term it finishes in the
// search line, or, for rows that aren't terms (the session filter-state
// history), an action to run instead.
export interface SuggestionItem {
  key: string;
  predicate?: Predicate;
  /** Where the typed words it completes begin, if before the current term. */
  start?: number;
  action?: () => void;
}

interface SuggestionSectionsProps {
  active: TermAt; // the term being typed
  tags: LineSuggestion[];
  tagCap: number;
  stale?: boolean; // the tags belong to an earlier term
  categories: CategoryLite[];
  onTake: (item: SuggestionItem) => void;
  onItemsChange: (items: SuggestionItem[]) => void; // report ordered rows
  highlightedKey: string | null; // row to render as highlighted
  // Assign a tag to the item under the cursor; omitted → no button.
  onApplyTag?: (tag: LineSuggestion) => void;
}

const SECTION_CAP = 8;

// Fixed values for the orientation: predicate (media.width vs media.height).
const ORIENTATION_VALUES = ['landscape', 'portrait', 'square'];

// Distinct-media counts stop counting here. Counting DISTINCT media_path is a
// per-row table walk in SQLite, and the huge autotag "Suggested" bucket
// (hundreds of thousands of items) took 20+ seconds per keystroke, stalling
// every other query on the shared connection. Every curated category is well
// under this cap, so their counts stay exact; capped ones render as "25000+".
const CATEGORY_COUNT_CAP = 25000;

// Lazy media count for a single rendered category row. Only mounted for
// categories that are actually shown, so we never fetch counts for the
// filtered-out / capped categories. staleTime: Infinity — the count is
// decoration, so one (possibly ~0.5s) query per category per session.
function CategoryCount({ label, enabled }: { label: string; enabled: boolean }) {
  const { data: count } = useQuery<number, Error>(
    ['suggest', 'category-count', label],
    () =>
      invoke('get-category-count', [label, CATEGORY_COUNT_CAP]) as Promise<number>,
    { enabled, refetchOnWindowFocus: false, staleTime: Infinity }
  );
  if (count === undefined) return null;
  return (
    <span className="suggestion-meta">
      {count >= CATEGORY_COUNT_CAP ? `${CATEGORY_COUNT_CAP}+` : count}
    </span>
  );
}

export default function SuggestionSections({
  active,
  tags,
  tagCap,
  stale = false,
  categories,
  onTake,
  onItemsChange,
  highlightedKey,
  onApplyTag,
}: SuggestionSectionsProps) {
  // The rows follow the term at once, so a key press can't take one for the
  // word before. Only their counts wait, so that the IPCs behind them don't
  // fire on every keystroke.
  const [debouncedText, setDebouncedText] = useState<string>(active.word);
  const debouncedSet = useRef(
    debounce((value: string) => setDebouncedText(value), SEARCH_DEBOUNCE_MS)
  );
  useEffect(() => {
    debouncedSet.current(active.word);
  }, [active.word]);
  useEffect(() => {
    const d = debouncedSet.current;
    return () => d.cancel();
  }, []);

  // In a namespace only its tags can finish the term.
  const tagsOnly = !!active.namespace;
  const liveTerm = active.word.toLowerCase();
  const { field } = active;
  const matchedCategories = tagsOnly || field === 'orientation'
    ? []
    : categories
        .filter((c) => c.label.toLowerCase().includes(liveTerm))
        .slice(0, SECTION_CAP);

  // Orientation — fixed values matched on the value itself or the
  // "orientation" keyword, so typing "land", "port", "sq", or "orien" all
  // surface the relevant rows. No data behind it, so nothing to debounce.
  const matchedOrientations = tagsOnly || field === 'category'
    ? []
    : ORIENTATION_VALUES.filter(
        (v) =>
          v.startsWith(liveTerm) ||
          (!field && 'orientation'.startsWith(liveTerm))
      );

  // Ordered rows: what is drawn, and what the arrow keys move through.
  const tagRows = tags.slice(0, tagCap).map((tag) => ({
    tag,
    item: {
      key: `tag:${tag.label}`,
      predicate: { type: 'tag', value: tag.label, exclude: false },
      start: tag.start,
    } as SuggestionItem,
  }));
  const categoryRows = matchedCategories.map(
    (c): SuggestionItem => ({
      key: `cat:${c.label}`,
      predicate: { type: 'category', value: c.label, exclude: false },
    })
  );
  const orientationRows = matchedOrientations.map(
    (v): SuggestionItem => ({
      key: `orient:${v}`,
      predicate: { type: 'orientation', value: v, exclude: false },
    })
  );
  // Rows for an earlier term can't be moved to: they are about to change
  // under the key press.
  const items = stale
    ? []
    : [...tagRows.map((r) => r.item), ...categoryRows, ...orientationRows];

  // Report the ordered items to the parent. Keyed on a signature so it only
  // fires when the set actually changes — a fresh `items` array every render
  // would otherwise loop with the parent's setState.
  const onItemsChangeRef = useRef(onItemsChange);
  onItemsChangeRef.current = onItemsChange;
  const itemsSignature = items.map((i) => `${i.key}@${i.start ?? ''}`).join('|');
  useEffect(() => {
    onItemsChangeRef.current(items);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [itemsSignature]);
  // The rows are gone with this component; so is anything to move to.
  useEffect(() => () => onItemsChangeRef.current([]), []);

  const rootRef = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!highlightedKey) return;
    rootRef.current
      ?.querySelector('.suggestion-row.highlighted')
      ?.scrollIntoView?.({ block: 'nearest' });
  }, [highlightedKey]);

  const rowProps = (item: SuggestionItem, extra = '') => ({
    className: `suggestion-row${extra}${
      highlightedKey === item.key ? ' highlighted' : ''
    }`,
    // Keep the caret in the line.
    onMouseDown: (e: React.MouseEvent) => e.preventDefault(),
    onClick: () => onTake(item),
  });

  return (
    <div className="suggestion-sections" ref={rootRef}>
      {tagRows.length > 0 && (
        <div className="suggestion-section">
          <div className="suggestion-section-label">Tags</div>
          {tagRows.map(({ tag, item }) => (
            <div
              key={item.key}
              title={displayTagLabel(tag.label)}
              {...rowProps(item, ' suggestion-tag')}
            >
              <span className="suggestion-prefix">#</span>
              <span className="suggestion-value">
                {displayTagLabel(tag.label)}
              </span>
              {tag.category && (
                <span className="suggestion-meta">{tag.category}</span>
              )}
              {onApplyTag && (
                <button
                  type="button"
                  className="suggestion-apply"
                  title={`Apply "${tag.label}" to the current item`}
                  onClick={(e) => {
                    e.stopPropagation();
                    onApplyTag(tag);
                  }}
                >
                  <TagPlusIcon />
                </button>
              )}
            </div>
          ))}
        </div>
      )}

      {categoryRows.length > 0 && (
        <div className="suggestion-section">
          <div className="suggestion-section-label">Categories</div>
          {categoryRows.map((item) => (
            <div
              key={item.key}
              {...rowProps(item, ' suggestion-row-category')}
            >
              <span className="suggestion-prefix">in:</span>
              <span className="suggestion-value">{item.predicate?.value}</span>
              <CategoryCount
                label={item.predicate?.value ?? ''}
                enabled={debouncedText === active.word}
              />
            </div>
          ))}
        </div>
      )}

      {orientationRows.length > 0 && (
        <div className="suggestion-section">
          <div className="suggestion-section-label">Orientation</div>
          {orientationRows.map((item) => (
            <div key={item.key} {...rowProps(item)}>
              <span className="suggestion-prefix">orientation:</span>
              <span className="suggestion-value">{item.predicate?.value}</span>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}
