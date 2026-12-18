// src/renderer/query/line-draft.ts
// What is typed in the search line but hasn't been run.
//
// The palette and the sidebar show one line, so its unrun text lives here
// rather than in either of them, and the state machine reads it when a tag is
// clicked: a click finishes a half-typed tag, and the rest of the text runs
// along with it.
import type { Predicate, Query } from './types';
import { isSimilarityPredicate, predicateKey } from './types';
import {
  fold,
  lineFromPredicates,
  lineText,
  parseLine,
  replaceTerm,
  tagLabelIndex,
  termAt,
  type LineContext,
} from './line';
import { applyTagClick, tagsFromQuery } from './reducer';

// ---- What the parser needs to know about the library ----

interface LibraryLineContext extends LineContext {
  /** False until both the categories and the tags have loaded. */
  ready: boolean;
}

interface Named {
  label: string;
}

const listeners = new Set<() => void>();
const notify = () => listeners.forEach((listener) => listener());

let categorySource: Named[] | undefined;
let tagSource: Named[] | undefined;
let context: LibraryLineContext = { categories: [], ready: false };

export const getLineContext = (): LibraryLineContext => context;

export function setLineContext(categories?: Named[], tags?: Named[]): void {
  if (categories === categorySource && tags === tagSource) return;
  categorySource = categories;
  tagSource = tags;
  // Built on first use: most lines have no exact term to look up, and the
  // library can have hundreds of thousands of tags.
  let index: Map<string, string[]> | undefined;
  context = {
    categories: (categories ?? []).map((c) => c.label),
    ready: !!categories && !!tags,
    get labels() {
      if (!index && tags) index = tagLabelIndex(tags.map((t) => t.label));
      return index;
    },
  };
  notify();
}

// ---- The draft ----

export interface LineDraft {
  text: string;
  caret: number;
  /** The line it was typed over. For any other search the draft is void. */
  base: string;
  /** Still typing: suggestions show. */
  open: boolean;
}

let draft: LineDraft | null = null;

export const getDraft = (): LineDraft | null => draft;

export function subscribeLine(listener: () => void): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

function setDraft(next: LineDraft | null) {
  if (next === draft) return;
  draft = next;
  notify();
}

export interface ShownLine {
  text: string;
  caret: number;
  /** Differs from the search that is running or on screen. */
  dirty: boolean;
  open: boolean;
}

export function shownLine(query: Query): ShownLine {
  const text = lineText(query);
  if (draft && (draft.base === text || draft.text.trim() === text)) {
    return {
      text: draft.text,
      caret: draft.caret,
      dirty: draft.text.trim() !== text,
      open: draft.open,
    };
  }
  return { text, caret: text.length, dirty: false, open: false };
}

export function editLine(query: Query, text: string, caret: number): void {
  setDraft({ text, caret, base: lineText(query), open: true });
}

export function moveCaret(query: Query, caret: number): void {
  const shown = shownLine(query);
  if (shown.caret === caret) return;
  setDraft({
    text: shown.text,
    caret,
    base: draft && shown.dirty ? draft.base : lineText(query),
    open: shown.open,
  });
}

export function closeSuggestions(): void {
  if (draft?.open) setDraft({ ...draft, open: false });
}

export function discardDraft(): void {
  setDraft(null);
}

/**
 * The results on screen now belong to this query. A draft that was run is done
 * with; one whose search was cancelled, or that was typed meanwhile, stays.
 */
export function settleDraft(query: Query): void {
  const text = lineText(query);
  if (draft && (draft.base !== text || draft.text.trim() === text)) {
    setDraft(null);
  }
}

// ---- Turning it into a search ----

/** The search this line asks for. Similarity chips have no text and stay. */
export function queryFromLine(text: string, query: Query): Query {
  const terms = parseLine(text, context).terms.map((t) => t.predicate);
  return {
    predicates: [...terms, ...query.predicates.filter(isSimilarityPredicate)],
    text: terms.length > 0 ? text.trim() : '',
  };
}

/** The query with any unrun text applied to it. */
export function withUnrunLine(query: Query): Query {
  const shown = shownLine(query);
  return shown.dirty ? queryFromLine(shown.text, query) : query;
}

/** A tag was clicked somewhere: the search that follows. Pure. */
export function clickTag(query: Query, label: string, mode: string): Query {
  const shown = shownLine(query);
  if (!shown.dirty) return applyTagClick(query, label, mode);

  const typed = termAt(shown.text, shown.caret, context);
  const term = parseLine(shown.text, context).terms.find(
    (t) => t.start <= shown.caret && shown.caret <= t.end
  )?.predicate;
  const halfTyped =
    typed &&
    term &&
    !typed.field &&
    !typed.exact &&
    !query.predicates.some((p) => predicateKey(p) === predicateKey(term));
  if (halfTyped) {
    const phrase = typed.phrases.find((p) =>
      fold(label).includes(fold(p.word))
    );
    const next = replaceTerm(
      shown.text,
      { start: phrase?.start ?? typed.start, end: typed.end },
      lineFromPredicates([
        {
          type: 'tag',
          value: label,
          exclude: !!typed.exclude,
          any: typed.any,
        },
      ])
    );
    return queryFromLine(next.text, query);
  }
  const next = queryFromLine(shown.text, query);
  // Typed exactly that tag without running it: the click runs it, rather than
  // toggling off something that was never on.
  const isActive = (q: Query) =>
    tagsFromQuery(q).includes(label) ||
    // Before the tags have loaded no typed name is known to be one.
    (!context.ready &&
      q.predicates.some(
        (p) => p.unresolved && !p.exclude && fold(p.value) === fold(label)
      ));
  if (isActive(next) && !isActive(query) && mode !== 'EXCLUSIVE') return next;
  return applyTagClick(mode === 'EXCLUSIVE' ? query : next, label, mode);
}

/**
 * Finish the term at the caret with a picked suggestion, keeping its operator
 * and namespace. `start` is where the typed words it completes begin, when
 * that is before the term at the caret.
 */
export function takeSuggestion(
  query: Query,
  suggestion: Predicate,
  start?: number
): void {
  const shown = shownLine(query);
  const typed = termAt(shown.text, shown.caret, context);
  if (!typed) return;
  // A row can be clicked just after the caret has moved to another term; the
  // place it was listed for is not this term's then.
  const from = typed.phrases.some(
    (p) => p.start === start && fold(suggestion.value).includes(fold(p.word))
  )
    ? (start as number)
    : typed.start;
  const next = replaceTerm(
    shown.text,
    { start: from, end: typed.end },
    lineFromPredicates([
      {
        ...suggestion,
        exclude: !!typed.exclude,
        any: typed.any,
        namespace: suggestion.type === 'tag' ? typed.namespace : undefined,
      },
    ])
  );
  setDraft({ ...next, base: lineText(query), open: false });
}
