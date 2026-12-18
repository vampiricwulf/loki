// line-support: is the media server new enough for the search line?
//
// The viewer and the server are updated separately. A job query condition a
// server doesn't know is ignored by it, which turns "the files in my search"
// into "every file in the library" — for tagging that is a nuisance, for
// dedupe it is data loss. So nothing carrying a line search is sent before the
// server has said (GET /health, features) that it understands one.

import type { Predicate } from './query/types';

const FEATURE = 'line-search';

/** Whether these only mean the right thing to a server that knows line searches. */
export function needsLineSearch(predicates: Predicate[]): boolean {
  return predicates.some(
    (p) =>
      p.type === 'term' ||
      p.type === 'tagword' ||
      p.type === 'title' ||
      !!p.any ||
      !!p.namespace ||
      !!p.unresolved
  );
}

export class LineSearchUnsupportedError extends Error {
  constructor() {
    super(
      'This search needs a newer media server. Update the media server, then try again.'
    );
    this.name = 'LineSearchUnsupportedError';
  }
}

// Only a "yes" is remembered: an old server may be updated while the viewer
// stays open.
let supported = false;

/** Test hook. */
export function resetLineSupport(): void {
  supported = false;
}

export async function ensureLineSearch(serverBase: string): Promise<void> {
  if (supported) return;
  const res = await fetch(`${serverBase}/health`, {
    signal: AbortSignal.timeout(5000),
  });
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  const { features } = await res.json();
  if (!Array.isArray(features) || !features.includes(FEATURE)) {
    throw new LineSearchUnsupportedError();
  }
  supported = true;
}

/** Call with a job's (or workflow's) input before posting it. */
export async function ensureJobSupported(
  serverBase: string,
  input: string
): Promise<void> {
  const m = /--query64=([A-Za-z0-9+/=]+)/.exec(input);
  if (m && atob(m[1]).includes('line:"')) await ensureLineSearch(serverBase);
}

/** What to tell the user when posting a job failed. */
export function jobErrorMessage(err: unknown, fallback: string): string {
  return err instanceof LineSearchUnsupportedError ? err.message : fallback;
}
