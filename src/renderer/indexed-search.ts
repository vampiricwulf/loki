// indexed-search: let the media server answer a library search.
//
// The server keeps the library's tags in memory and answers several times
// faster than reading the database does. It is optional: whenever it isn't
// running, has another library open or can't answer this search, the result is
// null and the viewer searches the database itself.

import type { Predicate } from './query/types';

const FEATURE = 'indexed-search';

// How long the server may take to start answering. It normally needs a few
// milliseconds, so a busy one shouldn't hold up a search.
const ANSWER_WITHIN = 3000;

// How long to leave a server alone that wasn't there or is too old.
const ASK_AGAIN_AFTER = 30_000;

let supported = false;
let nextCheck = 0;

/** Test hook. */
export function resetIndexedSearch(): void {
  supported = false;
  nextCheck = 0;
}

// Searches don't wait for this: on Windows, finding out that nothing listens
// on a port can take two seconds.
async function check(base: string): Promise<void> {
  if (Date.now() < nextCheck) return;
  nextCheck = Date.now() + ASK_AGAIN_AFTER;
  try {
    const res = await fetch(`${base}/health`, {
      signal: AbortSignal.timeout(5000),
    });
    const { features } = await res.json();
    supported = Array.isArray(features) && features.includes(FEATURE);
  } catch {
    supported = false;
  }
}

export async function indexedSearch(query: {
  base: string;
  token: string | null | undefined;
  library: string;
  predicates: Predicate[];
  mode: string;
  signal: AbortSignal;
}): Promise<any[] | null> {
  const { base, token, library, predicates, mode, signal } = query;
  if (!token || !library) return null;
  if (!supported) {
    check(base);
    return null;
  }
  const request = new AbortController();
  const stop = () => request.abort();
  signal.addEventListener('abort', stop);
  const timer = setTimeout(stop, ANSWER_WITHIN);
  try {
    const res = await fetch(`${base}/api/media/query`, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        Authorization: `Bearer ${token}`,
      },
      body: JSON.stringify({ predicates, mode, library }),
      signal: request.signal,
    });
    clearTimeout(timer);
    return res.ok ? await res.json() : null;
  } catch (err) {
    if (signal.aborted) throw err;
    // Stopped, or replaced by another version: look before the next search.
    supported = false;
    nextCheck = 0;
    return null;
  } finally {
    clearTimeout(timer);
    signal.removeEventListener('abort', stop);
  }
}
