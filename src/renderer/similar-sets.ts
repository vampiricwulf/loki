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
  /**
   * The files that look like one outside their set, four lists that go
   * together: their paths, the numbers `lists` names them by, where each
   * stands in the order of a set (lower is better; one order for all of
   * them), and the numbers of the files each looks like. A pair is in one of
   * its two files' lists. Not from older servers.
   */
  near?: { paths: string[]; ids: number[]; ranks: number[]; lists: number[][] };
};

/** `near` made ready: the same files, best first, and which look alike. */
export type SimilarLinks = {
  paths: string[];
  /** path -> its place in `paths`. */
  at: Map<string, number>;
  /** `to[start[i]]` up to `to[start[i + 1]]` are what `paths[i]` looks like. */
  start: Int32Array;
  to: Int32Array;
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
  /** Left out when no file looks like one outside its set. */
  links?: SimilarLinks;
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

function indexLinks(near: RawSimilarSets['near']): SimilarLinks | undefined {
  if (!near?.paths.length) return undefined;
  const order = near.paths
    .map((_, i) => i)
    .sort((a, b) => near.ranks[a] - near.ranks[b]);
  const paths = order.map((i) => near.paths[i]);
  const byId = new Map(order.map((i, place) => [near.ids[i], place]));
  // Each pair twice, once from either file: counted, then filled in. A
  // number without a file is of one that has gone since the job ran.
  const each = (fn: (from: number, other: number) => void) =>
    order.forEach((i, place) =>
      near.lists[i]?.forEach((id) => {
        const other = byId.get(id);
        if (other !== undefined && other !== place) {
          fn(place, other);
          fn(other, place);
        }
      })
    );
  const start = new Int32Array(paths.length + 1);
  each((from) => {
    start[from + 1] += 1;
  });
  for (let i = 0; i < paths.length; i += 1) start[i + 1] += start[i];
  const to = new Int32Array(start[paths.length]);
  const next = start.slice(0, paths.length);
  each((from, other) => {
    to[next[from]] = other;
    next[from] += 1;
  });
  return { paths, at: new Map(paths.map((p, i) => [p, i])), start, to };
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
  return { ...raw, byPath, links: indexLinks(raw.near) };
}

/**
 * The files stored as looking like `path`: those of its set, itself among
 * them, and then those outside its set, best first.
 */
export function lookAlikes(sets: SimilarSets, path: string): string[] {
  const set = sets.byPath.get(path)?.set;
  const { links } = sets;
  const at = links?.at.get(path);
  const elsewhere =
    links && at !== undefined
      ? Array.from(links.to.subarray(links.start[at], links.start[at + 1]))
          .sort((a, b) => a - b)
          .map((i) => links.paths[i])
      : [];
  return [...(set === undefined ? [] : sets.sets[set]), ...elsewhere];
}

export type Collapsed = {
  items: Item[];
  /** path -> how many files its item stands for; only those with two or more. */
  counts: Map<string, number>;
  /** The same with files that are exact copies counted once. */
  distinct: Map<string, number>;
  /** The same with copies and files that look the same counted once. */
  unmatched: Map<string, number>;
  /** The path of each file that isn't listed -> that of the item it is behind. */
  behind: Map<string, string>;
};

/**
 * `list` with one item for files that look alike: going through its files
 * best first, a file is listed unless a better listed one is in its set or
 * is stored as looking like it. So no two listed files look alike, and each
 * file that isn't listed is behind one that leads to it: the side bar shows
 * that one's set and look-alikes. The items keep their places. Items that
 * mark a moment in a file stay as they are; hiding them would hide the mark.
 *
 * In the whole library that is one item per set, its best file. A search can
 * leave out a set's best file, and then the best of its files that were
 * found stands for the rest, unless it looks like a better file of another
 * set that is listed.
 */
export function collapseSimilar(list: Item[], sets: SimilarSets): Collapsed {
  const { links } = sets;
  // The first item of each file that is in a set or looks like another.
  const listed = new Map<string, Item>();
  // The files of each set in the list, and those that look like another.
  const inSet = new Map<number, { path: string; place: number }[]>();
  const linked: number[] = [];
  for (const item of list) {
    if (!item.timeStamp && !listed.has(item.path)) {
      const at = sets.byPath.get(item.path);
      const link = links?.at.get(item.path);
      if (at || link !== undefined) listed.set(item.path, item);
      if (at) {
        const files = inSet.get(at.set);
        if (files) files.push({ path: item.path, place: at.rank });
        else inSet.set(at.set, [{ path: item.path, place: at.rank }]);
      }
      if (link !== undefined) linked.push(link);
    }
  }
  const behind = new Map<string, string>();
  if (links && linked.length > 1) {
    // Best first. A set orders its files the same way, so by the time a file
    // comes up, every better file of its set that looks like another has.
    linked.sort((a, b) => a - b);
    const kept = new Uint8Array(links.paths.length);
    // The best file of each set that is listed for all that is known so far:
    // at first one that looks like no file outside its set.
    const front = new Map<number, { path: string; place: number }>();
    inSet.forEach((files, set) =>
      files.forEach((f) => {
        if (!links.at.has(f.path) && !(f.place > (front.get(set) ?? f).place))
          front.set(set, f);
      })
    );
    linked.forEach((i) => {
      const path = links.paths[i];
      const at = sets.byPath.get(path);
      const own = at && front.get(at.set);
      // Behind the item of its own set, if that is a better file: either
      // would do, and the number on a set's item stays the set's.
      if (at && own && own.place < at.rank) {
        behind.set(path, own.path);
        return;
      }
      let other = -1;
      for (let k = links.start[i]; k < links.start[i + 1]; k += 1) {
        const to = links.to[k];
        if (to < i && kept[to] && (other === -1 || to < other)) other = to;
      }
      if (other !== -1) {
        behind.set(path, links.paths[other]);
        return;
      }
      kept[i] = 1;
      if (at) front.set(at.set, { path, place: at.rank });
    });
  }
  // Each set's best file that no look-alike hides stands for the others.
  inSet.forEach((files) => {
    const free = files.filter((f) => !behind.has(f.path));
    if (free.length < 2) return;
    const best = free.reduce((a, b) => (b.place < a.place ? b : a));
    free.forEach((f) => f !== best && behind.set(f.path, best.path));
  });
  const counts = new Map<string, number>();
  const distinct = new Map<string, number>();
  const unmatched = new Map<string, number>();
  if (behind.size === 0)
    return { items: list, counts, distinct, unmatched, behind };
  // A file of a set is a copy of, or looks the same as, files of that set
  // only: a number for each of those, and one of its own for any other file.
  const SETS = 2 ** 21;
  const keys = (path: string, into: [Set<number>, Set<number>]) => {
    const at = sets.byPath.get(path);
    const own = -1 - (links?.at.get(path) ?? 0);
    into[0].add(at ? at.set * SETS + at.first : own);
    into[1].add(at ? at.set * SETS + at.match : own);
  };
  const files = new Map<string, [Set<number>, Set<number>]>();
  behind.forEach((keeper, path) => {
    let of = files.get(keeper);
    if (!of) {
      of = [new Set(), new Set()];
      files.set(keeper, of);
      keys(keeper, of);
    }
    keys(path, of);
    counts.set(keeper, (counts.get(keeper) ?? 1) + 1);
  });
  files.forEach(([firsts, matches], keeper) => {
    if (firsts.size > 1) distinct.set(keeper, firsts.size);
    if (matches.size > 1) unmatched.set(keeper, matches.size);
  });
  const items = list.filter(
    (item) =>
      item.timeStamp ||
      (!behind.has(item.path) &&
        (!counts.has(item.path) || listed.get(item.path) === item))
  );
  return { items, counts, distinct, unmatched, behind };
}
