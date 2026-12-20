import type { Item } from './state';

// Sets of near-identical images, built by the media server's "Group Similar
// Files" job, and the list step that shows one item per set.

/** What load-similar-sets answers. */
export type RawSimilarSets = {
  /** Unix seconds of the job's last run; 0 before the first. */
  runAt: number;
  /** The similarity in percent that run used. */
  threshold: number;
  /** Each set's paths, the one that should stand for it first. */
  sets: string[][];
  /**
   * For each path in `sets`, the place in its set of the first file with the
   * same contents, its own if there is none before it. Not from older servers.
   */
  copies?: number[][];
  /**
   * The same for the first file that looks the same (a score that shows as
   * 100%) and is censored as much. Not from older servers.
   */
  matches?: number[][];
};

export type SimilarSets = RawSimilarSets & {
  /**
   * path -> its set's index, its place in the set, its first copy's, and the
   * place of the first file it is a copy of or matches.
   */
  byPath: Map<
    string,
    { set: number; rank: number; first: number; match: number }
  >;
};

/**
 * For each place, the first place it is tied to through `copies` and
 * `matches`. A copy can have a scan of an older version of its file, and so
 * match nothing: it still belongs with what it is a copy of.
 */
function joined(size: number, ...firsts: (number[] | undefined)[]): number[] {
  const root = Array.from({ length: size }, (_, i) => i);
  const find = (i: number): number => {
    let at = i;
    while (root[at] !== at) at = root[at];
    root[i] = at;
    return at;
  };
  for (let i = 0; i < size; i += 1) {
    firsts.forEach((first) => {
      const a = find(i);
      const b = find(first?.[i] ?? i);
      if (a !== b) root[Math.max(a, b)] = Math.min(a, b);
    });
  }
  return root.map((_, i) => find(i));
}

export function indexSimilarSets(raw: RawSimilarSets): SimilarSets {
  const byPath: SimilarSets['byPath'] = new Map();
  raw.sets.forEach((paths, set) => {
    const match = joined(paths.length, raw.copies?.[set], raw.matches?.[set]);
    paths.forEach((path, rank) =>
      byPath.set(path, {
        set,
        rank,
        first: raw.copies?.[set]?.[rank] ?? rank,
        match: match[rank],
      })
    );
  });
  return { ...raw, byPath };
}

export type Collapsed = {
  items: Item[];
  /** path -> how many files its item stands for; only those with two or more. */
  counts: Map<string, number>;
  /** The same with files that are exact copies counted once. */
  distinct: Map<string, number>;
  /** The same with copies and files that look the same counted once. */
  unmatched: Map<string, number>;
};

/**
 * `list` with one item per set: of the set's files in the list, the one the
 * job ranked best, in its own place. Items that mark a moment in a file stay
 * as they are; hiding them would hide the mark.
 */
export function collapseSimilar(list: Item[], sets: SimilarSets): Collapsed {
  type Best = {
    item: Item;
    rank: number;
    paths: Set<string>;
    firsts: Set<number>;
    matches: Set<number>;
  };
  const bySet = new Map<number, Best>();
  for (const item of list) {
    const at = item.timeStamp ? undefined : sets.byPath.get(item.path);
    if (at) {
      const best = bySet.get(at.set);
      if (!best) {
        bySet.set(at.set, {
          item,
          rank: at.rank,
          paths: new Set([item.path]),
          firsts: new Set([at.first]),
          matches: new Set([at.match]),
        });
      } else {
        best.paths.add(item.path);
        best.firsts.add(at.first);
        best.matches.add(at.match);
        if (at.rank < best.rank) {
          best.rank = at.rank;
          best.item = item;
        }
      }
    }
  }
  const counts = new Map<string, number>();
  const distinct = new Map<string, number>();
  const unmatched = new Map<string, number>();
  bySet.forEach(({ item, paths, firsts, matches }) => {
    if (paths.size > 1) counts.set(item.path, paths.size);
    if (firsts.size > 1) distinct.set(item.path, firsts.size);
    if (matches.size > 1) unmatched.set(item.path, matches.size);
  });
  if (counts.size === 0) return { items: list, counts, distinct, unmatched };
  const items = list.filter((item) => {
    const at = item.timeStamp ? undefined : sets.byPath.get(item.path);
    const best = at && bySet.get(at.set);
    return !best || best.paths.size < 2 || best.item === item;
  });
  return { items, counts, distinct, unmatched };
}
