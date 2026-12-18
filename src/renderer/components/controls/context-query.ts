// Pure query-string builders for the context palette. Kept in their own module
// (no XState / platform imports) so they can be unit-tested directly without
// dragging in the renderer's state/platform module graph.

import { needsLineSearch } from '../../line-support';
import type { Predicate } from '../../query/types';

// Wrap a value in double quotes so multi-word values (e.g. "Exchange Student")
// survive the server lexer's whitespace splitting. Embedded quotes are escaped.
export function quoteValue(value: string): string {
  return `"${value.replace(/"/g, '\\"')}"`;
}

// Map a unified predicate type to its legacy task-query prefix. The task query
// path (autotag/embed/metadata via getMediaPathsByQueryFast) uses the legacy
// lexer, which understands tag/category/path/description/hash, AND/OR/NOT and
// parentheses. visual/similar/clip predicates have no legacy/SQL representation
// (they need the embedding backend), so they are omitted from task queries.
export const LEGACY_PREFIX: Partial<Record<Predicate['type'], string>> = {
  tag: 'tag:',
  category: 'category:',
  path: 'path:',
  description: 'description:',
  hash: 'hash:',
  orientation: 'orientation:',
  // Face-presence filter (faces:ungrouped) — the server task lexer compiles
  // it to an EXISTS over the face table (media/search.go).
  faces: 'faces:',
  // Duplicate-candidate groups (dupe:<id> | pending | any) — media/search.go
  // compiles it to an EXISTS over duplicate_member.
  dupe: 'dupe:',
};

// Predicate types whose unified-query semantics are a substring match (the
// client filters with LIKE '%value%' — see query/types.ts). The server's task
// lexer only produces a LIKE when the value contains a wildcard, so these must
// be serialized as '*value*'; a bare value would be an exact `=` match.
const SUBSTRING_TYPES = new Set<Predicate['type']>([
  'path',
  'description',
  'hash',
]);

function legacyClause(p: Predicate): string | null {
  const prefix = LEGACY_PREFIX[p.type];
  if (!prefix || !p.value) return null;
  const value = SUBSTRING_TYPES.has(p.type) ? `*${p.value}*` : p.value;
  const clause = `${prefix}${quoteValue(value)}`;
  return p.exclude ? `NOT ${clause}` : clause;
}

// Serialize the unified query predicates into the legacy task-query string,
// mirroring BuildMediaQuery's LEFT-ASSOCIATIVE per-predicate join composition
// (parenthesized so the legacy parser's precedence matches the unified query).
// This is what makes context-menu task actions operate on EXACTLY the media the
// search input shows — not just the include-tags. Returns "" when no predicate
// is representable (e.g. filesystem browsing, or a visual-only query).
export function buildLegacyQuery(
  predicates: Predicate[],
  filteringMode: string
): string {
  const defaultJoin = filteringMode === 'OR' ? 'OR' : 'AND'; // EXCLUSIVE -> AND
  let expr = '';
  for (const p of predicates) {
    const clause = legacyClause(p);
    if (!clause) continue;
    if (!expr) {
      expr = clause;
      continue;
    }
    const join = p.join === 'AND' || p.join === 'OR' ? p.join : defaultJoin;
    expr = `(${expr} ${join} ${clause})`;
  }
  return expr;
}

// Types the server resolves through the embedding index. They have no job-query
// form: a job on such a search gets the files it lists (see hasSimilarity).
const SIMILARITY_TYPES = new Set<Predicate['type']>([
  'similar',
  'visual',
  'clip',
  'face',
]);

/** Whether a job can only be given this search as the list of its files. */
export function hasSimilarity(predicates: Predicate[]): boolean {
  return predicates.some((p) => p.value && SIMILARITY_TYPES.has(p.type));
}

/** Predicates a job query can carry. */
function jobPredicates(predicates: Predicate[]): Predicate[] {
  return predicates.filter((p) => p.value && !SIMILARITY_TYPES.has(p.type));
}

// The whole search as one job condition, line:"<base64url JSON>" (see
// lineConditionSQL in media-server/media/linesearch.go). Encoded rather than
// spelled out so that no quote, wildcard or backslash in a value can change
// which files the job runs on.
function lineCondition(predicates: Predicate[]): string {
  const json = JSON.stringify(
    predicates.map(({ type, value, exclude, any, namespace, unresolved }) => ({
      type,
      value,
      // Left out when not set (JSON.stringify drops undefined).
      exclude: exclude || undefined,
      any: any || undefined,
      namespace: namespace || undefined,
      unresolved: unresolved || undefined,
    }))
  );
  const binary = new TextEncoder()
    .encode(json)
    .reduce((s, b) => s + String.fromCharCode(b), '');
  const data = btoa(binary)
    .replace(/\+/g, '-')
    .replace(/\//g, '_')
    .replace(/=+$/, '');
  return `line:"${data}"`;
}

/** The job query for the search on screen; "" when nothing in it has a job form. */
export function buildJobQuery(predicates: Predicate[]): string {
  const sendable = jobPredicates(predicates);
  return needsLineSearch(sendable)
    ? lineCondition(sendable)
    : buildLegacyQuery(
        // The search on screen has one combining rule and ignores joins.
        sendable.map(({ join, ...p }) => p),
        'AND'
      );
}

/** If initialFile is a media file path, return its parent directory; otherwise return as-is. */
export function getDirFromInitialFile(initialFile: string): string {
  const lastSegment = initialFile.split(/[/\\]/).pop() || '';
  if (lastSegment.includes('.')) {
    const sep = initialFile.includes('\\') ? '\\' : '/';
    const idx = initialFile.lastIndexOf(sep);
    let dir = idx > 0 ? initialFile.slice(0, idx) : initialFile;
    // Ensure Windows drive-letter roots keep their trailing separator (e.g. "D:" → "D:\")
    if (/^[A-Za-z]:$/.test(dir)) {
      dir += sep;
    }
    return dir;
  }
  return initialFile;
}

/**
 * Build the path query for a filesystem-loaded library context so it matches
 * the *current* list view.
 *
 * - Non-recursive: `pathdir:"dir"` matches files directly inside the directory
 *   only (server expands it to `LIKE 'dir/%' AND NOT LIKE 'dir/%/%'`).
 * - Recursive: the list view includes files from every subdirectory, so the
 *   query must match all paths *under* the directory. We emit a trailing-`*`
 *   wildcard, which the server's query lexer turns into a prefixed LIKE
 *   (`path:"dir/*"` → `m.path LIKE 'dir/%'`) — exactly the nested rows the
 *   `pathdir` form deliberately excludes via its `NOT LIKE 'dir/%/%'` clause.
 */
export function buildLibraryPathQuery(
  initialFile: string,
  recursive: boolean
): string {
  const dir = getDirFromInitialFile(initialFile);
  if (!recursive) {
    return `pathdir:"${dir}"`;
  }
  const sep = dir.includes('\\') ? '\\' : '/';
  const base = dir.endsWith(sep) ? dir : dir + sep;
  return `path:"${base}*"`;
}
