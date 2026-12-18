// src/renderer/query/reducer.ts
import type { BlendNode, Predicate, Query } from './types';
import { predicateKey, isSimilarityPredicate, similarityLimit, SIMILARITY_LIMIT_MAX, SIMILARITY_LIMIT_STEP } from './types';

// The typed line belongs to these terms: keep it while they stay the same (only
// similarity chips changed), else it is written afresh from them.
const termsOf = (predicates: Predicate[]) =>
  predicates
    .filter((p) => !isSimilarityPredicate(p))
    .map(predicateKey)
    .join('\n');

function withPredicates(q: Query, predicates: Predicate[]): Query {
  return q.text !== undefined && termsOf(q.predicates) === termsOf(predicates)
    ? { predicates, text: q.text }
    : { predicates };
}

export function addPredicate(q: Query, p: Predicate): Query {
  const key = predicateKey(p);
  if (q.predicates.some((x) => predicateKey(x) === key)) return q;
  return withPredicates(q, [...q.predicates, p]);
}

export function removePredicate(q: Query, key: string): Query {
  return withPredicates(
    q,
    q.predicates.filter((x) => predicateKey(x) !== key)
  );
}

export function toggleExclude(q: Query, key: string): Query {
  const target = q.predicates.find((x) => predicateKey(x) === key);
  if (!target) return q;
  // Guard: never produce an all-exclude query (no positive/include anchor).
  // Such a query has nothing to drive from and scans the entire media table
  // ("everything except X"), which can hang/crash the app on a large library.
  // Block toggling the last remaining include predicate to exclude.
  if (!target.exclude) {
    const hasOtherInclude = q.predicates.some(
      (x) => predicateKey(x) !== key && !x.exclude
    );
    if (!hasOtherInclude) return q; // would leave zero includes — no-op
  }
  return withPredicates(
    q,
    q.predicates.map((x) =>
      predicateKey(x) === key ? { ...x, exclude: !x.exclude } : x
    )
  );
}

// A tag was renamed server-side (person rename cascades to taxonomy rows):
// any tag chip filtering on the old label must follow it, or the active view
// silently becomes "matches nothing". Returns the SAME query object when no
// chip referenced the old name, so callers can skip the re-query.
export function renameTagPredicate(q: Query, from: string, to: string): Query {
  if (!from || !to || from === to) return q;
  let changed = false;
  const predicates = q.predicates.map((p) => {
    if (p.type === 'tag' && p.value === from) {
      changed = true;
      return { ...p, value: to };
    }
    return p;
  });
  return changed ? { predicates } : q;
}

// A tag click edits the search by the click mode. AND/OR: toggle the tag.
// EXCLUSIVE: the tag replaces the entire query (or clears it if it was active).
export function applyTagClick(q: Query, tag: string, mode: string): Query {
  const isActive = (p: Predicate) =>
    p.type === 'tag' && !p.exclude && p.value === tag;
  if (q.predicates.some(isActive)) {
    if (mode === 'EXCLUSIVE') return { predicates: [] };
    return withPredicates(
      q,
      q.predicates.filter((p) => !isActive(p))
    );
  }
  return addPredicateWithMode(
    q,
    { type: 'tag', value: tag, exclude: false },
    mode
  );
}

// What clicks and links add, as opposed to what can only be typed.
const CLICKED_TYPES: Predicate['type'][] = ['tag', 'hash', 'dupe', 'faces'];

// A click or a link (a tag, the Hash row, a duplicate group, Ungrouped) adds a
// term the way the click mode says:
//   AND        one more condition
//   OR         one more alternative: a ~ term. The first one makes the terms
//              clicked before it alternatives too, so it means "either"
//   EXCLUSIVE  the whole query
export function addPredicateWithMode(
  q: Query,
  p: Predicate,
  mode: string
): Query {
  if (mode === 'EXCLUSIVE') return { predicates: [p] };
  const isSame = (x: Predicate) =>
    x.type === p.type && x.value === p.value && x.exclude === p.exclude;
  if (q.predicates.some(isSame)) return q;
  if (mode !== 'OR' || p.exclude || isSimilarityPredicate(p)) {
    return addPredicate(q, p);
  }
  const hasAlternatives = q.predicates.some((x) => x.any);
  return withPredicates(q, [
    ...q.predicates.map((x) =>
      !hasAlternatives && !x.exclude && CLICKED_TYPES.includes(x.type)
        ? { ...x, any: true }
        : x
    ),
    { ...p, any: true },
  ]);
}

// "Search by meaning" adds to the typed line whatever the click mode is;
// EXCLUSIVE only replaces the other similarity chips.
export function addMeaningSearch(q: Query, p: Predicate, mode: string): Query {
  if (mode !== 'EXCLUSIVE') return addOrMergeSimilarityPredicate(q, p, mode);
  return withPredicates(q, [
    ...q.predicates.filter((x) => !isSimilarityPredicate(x)),
    p,
  ]);
}

// Adding an EMBEDDING-SPACE predicate (similar/clip image or visual text)
// treats the filtering mode specially so components can be STACKED into one
// latent-space query: EXCLUSIVE replaces the whole query (the classic
// find-similar), but in AND/OR, when an embedding predicate already exists,
// the new image/text is merged into it as a blend node — the server combines
// the vectors into one — instead of intersecting independent top-N path sets
// (which mostly returns nothing). Works in every direction: image onto text,
// text onto image, image onto image. Face predicates never merge (different
// embedding space).
const EMBEDDING_TYPES = ['similar', 'clip', 'visual'] as const;

function isEmbeddingType(t: Predicate['type']): boolean {
  return (EMBEDDING_TYPES as readonly string[]).includes(t);
}

export function addOrMergeSimilarityPredicate(
  q: Query,
  p: Predicate,
  mode: string
): Query {
  if (mode === 'EXCLUSIVE' || !isEmbeddingType(p.type)) {
    return addPredicateWithMode(q, p, mode);
  }
  const target = q.predicates.find(
    (x) => isEmbeddingType(x.type) && !x.exclude
  );
  if (!target) return addPredicate(q, p);
  const node: BlendNode =
    p.type === 'visual'
      ? // Text joins at half strength (same default as the popover's add-
        // concept input) so it steers rather than overwhelms the base.
        { kind: 'text', value: p.value, weight: 0.5 }
      : { kind: p.type === 'similar' ? 'image' : 'clip', value: p.value };
  let next = addBlendNode(q, predicateKey(target), node);
  // A predicate that already carries blend nodes (e.g. a group similarity
  // search built from a multi-selection) folds them all into the target —
  // dropping them would silently shrink the group to its first item.
  const key = predicateKey(target);
  for (const extra of effectiveBlendNodes(p)) {
    next = addBlendNode(next, key, extra);
  }
  return next;
}

// groupSimilarPredicate builds ONE composite 'similar' predicate for a
// multi-item selection: the first path is the base value and every other path
// joins as an equal-weight image node. The server combines all the vectors
// into a single query (the group centroid), so results rank by similarity to
// the selection as a whole rather than to any single item.
export function groupSimilarPredicate(
  paths: string[]
): Predicate {
  const [base, ...rest] = paths;
  const p: Predicate = { type: 'similar', value: base, exclude: false };
  const nodes = rest
    .filter((v, i) => v !== base && rest.indexOf(v) === i)
    .map((value): BlendNode => ({ kind: 'image', value }));
  if (nodes.length) p.nodes = nodes;
  return p;
}

// migrateLegacyBlend folds the old single-text blend fields into `nodes` so
// every node mutation works on one uniform list. Index 0 is always the legacy
// text when it existed, matching what the popover renders.
function migrateLegacyBlend(p: Predicate): Predicate {
  if (!p.text || !p.text.trim()) return p;
  const next: Predicate = {
    ...p,
    nodes: [
      { kind: 'text', value: p.text.trim(), weight: p.textWeight ?? 0.5 },
      ...(p.nodes ?? []),
    ],
  };
  delete next.text;
  delete next.textWeight;
  return next;
}

// effectiveBlendNodes is the uniform node view of a predicate for rendering:
// the migrated legacy text (if any) followed by the explicit nodes.
export function effectiveBlendNodes(p: Predicate): BlendNode[] {
  return migrateLegacyBlend(p).nodes ?? [];
}

// Append a blend node to the similarity predicate at `key` (deduped against
// the base value and existing nodes).
export function addBlendNode(q: Query, key: string, node: BlendNode): Query {
  return withPredicates(
    q,
    q.predicates.map((x) => {
      if (predicateKey(x) !== key) return x;
      const p = migrateLegacyBlend(x);
      if (p.value === node.value) return p; // already the base image
      const nodes = p.nodes ?? [];
      if (nodes.some((n) => n.kind === node.kind && n.value === node.value)) {
        return p;
      }
      return { ...p, nodes: [...nodes, node] };
    })
  );
}

// Remove the blend node at `index` (indices match effectiveBlendNodes).
export function removeBlendNode(q: Query, key: string, index: number): Query {
  return withPredicates(
    q,
    q.predicates.map((x) => {
      if (predicateKey(x) !== key) return x;
      const p = migrateLegacyBlend(x);
      const nodes = (p.nodes ?? []).filter((_, i) => i !== index);
      if (nodes.length === 0) {
        const rest: Predicate = { ...p };
        delete rest.nodes;
        return rest;
      }
      return { ...p, nodes };
    })
  );
}

// Patch the blend node at `index` (weight / negative toggle).
export function updateBlendNode(
  q: Query,
  key: string,
  index: number,
  patch: Partial<Pick<BlendNode, 'weight' | 'negative' | 'value'>>
): Query {
  return withPredicates(
    q,
    q.predicates.map((x) => {
      if (predicateKey(x) !== key) return x;
      const p = migrateLegacyBlend(x);
      return {
        ...p,
        nodes: (p.nodes ?? []).map((n, i) =>
          i === index ? { ...n, ...patch } : n
        ),
      };
    })
  );
}

// Set how the composite at `key` is scored: 'blend' (centroid average) or
// 'shared' (must match every positive component). 'blend' is the default, so
// selecting it removes the field to keep predicates canonical.
export function setPredicateBlendMode(
  q: Query,
  key: string,
  mode: 'blend' | 'shared'
): Query {
  return withPredicates(
    q,
    q.predicates.map((x) => {
      if (predicateKey(x) !== key) return x;
      if (mode === 'shared') return { ...x, blendMode: 'shared' };
      const next: Predicate = { ...x };
      delete next.blendMode;
      return next;
    })
  );
}

// Patch a predicate's blend fields (text / textWeight) in place, keyed by
// predicateKey (which ignores blend fields, so the chip identity is stable
// while its blend is edited). Clearing the text drops the whole blend.
export function updatePredicateBlend(
  q: Query,
  key: string,
  patch: { text?: string; textWeight?: number }
): Query {
  return withPredicates(
    q,
    q.predicates.map((x) => {
      if (predicateKey(x) !== key) return x;
      const next = { ...x, ...patch };
      if (!next.text || !next.text.trim()) {
        delete next.text;
        delete next.textWeight;
      }
      return next;
    })
  );
}

// Widen a similarity chip by one step (SIMILARITY_LIMIT_STEP more results).
export function widenPredicate(q: Query, key: string): Query {
  return withPredicates(
    q,
    q.predicates.map((x) =>
      predicateKey(x) === key && isSimilarityPredicate(x)
        ? { ...x, limit: Math.min(SIMILARITY_LIMIT_MAX, similarityLimit(x) + SIMILARITY_LIMIT_STEP) }
        : x
    )
  );
}

// Searches saved before the search line combined their predicates left to right
// with a per-predicate join. All-AND, all-OR and (a or b) and c carry over
// exactly; (a and b) or c has no line of its own and becomes the nearest one.
export function upgradeQuery(q: Query): { query: Query; exact: boolean } {
  if (q.text !== undefined || !q.predicates.some((p) => p.join)) {
    return { query: q, exact: true };
  }
  // The first predicate's join has nothing to its left to combine with.
  const isOr = q.predicates.map((p, i) => i > 0 && p.join === 'OR');
  const ors = isOr.filter(Boolean).length;
  const alternatives = new Set<number>();
  q.predicates.forEach((p, i) => {
    if (!isOr[i] || p.exclude || isSimilarityPredicate(p)) return;
    const before = q.predicates[i - 1];
    if (!before.exclude && !isSimilarityPredicate(before)) {
      alternatives.add(i - 1);
    }
    alternatives.add(i);
  });
  return {
    query: {
      predicates: q.predicates.map(({ join, ...p }, i) =>
        alternatives.has(i) ? { ...p, any: true } : p
      ),
    },
    // Joined left to right, alternatives are only a group of their own when
    // they come first.
    exact:
      ors === 0 ||
      (isOr.slice(1, ors + 1).every(Boolean) && alternatives.size === ors + 1),
  };
}

// Project the active (included) tag values from a query — the legacy
// dbQuery.tags view derives from this so it can never desync from `query`.
// These are applied to files dropped on the view, so only real tags count.
export function tagsFromQuery(q: Query): string[] {
  return q.predicates
    .filter((p) => p.type === 'tag' && !p.exclude && !p.unresolved)
    .map((p) => p.value);
}
