// src/renderer/query/line.ts
// The search line: one line of text, read the way E-Hentai reads its search
// box (https://ehwiki.org/wiki/Gallery_Searching).
//
//   smile            a word start in any tag, or anywhere in the file name
//   "long hair"      one term; long_hair is the same
//   smile$           exactly that tag
//   -comic           leaves matches out
//   ~beach ~pool     at least one of the ~ terms
//   people:anna      only tags in that category; tag: any category, title: the
//                    file name; comment: path: hash: in: orientation: faces: dupe:
//
// Inside quotes everything is literal except a final $. "" is a literal quote
// and a final $$ a literal $, so every tag can be written exactly. There is no
// backslash escape: paths are full of backslashes.
import type { Predicate, PredicateType, Query } from './types';
import { isSimilarityPredicate, predicateKey } from './types';

export interface LineContext {
  /** Category names; each is a namespace. */
  categories: string[];
  /** See tagLabelIndex. Without it no exact term counts as a known tag. */
  labels?: ReadonlyMap<string, string[]>;
}

export interface LineTerm {
  start: number;
  end: number;
  predicate: Predicate;
}

export interface TermAt {
  start: number;
  end: number;
  /** What has been typed of the tag, without quotes, $ or wildcard. */
  word: string;
  exclude?: boolean;
  any?: boolean;
  namespace?: string;
  /** A value of in: or orientation:, not a tag. `word` can be empty. */
  field?: 'category' | 'orientation';
  /** Finished with a $. */
  exact?: boolean;
  /**
   * The same spot read as a longer tag: the unquoted words before it joined
   * on, longest first ("very long ha", "long ha").
   */
  phrases: { start: number; word: string }[];
}

// E-Hentai's short namespace names, usable when the full category exists.
const SHORT_NAMES: Record<string, string> = {
  a: 'artist',
  c: 'character',
  char: 'character',
  cos: 'cosplayer',
  f: 'female',
  g: 'group',
  circle: 'group',
  l: 'language',
  lang: 'language',
  loc: 'location',
  m: 'male',
  x: 'mixed',
  o: 'other',
  p: 'parody',
  series: 'parody',
  r: 'reclass',
};

// Qualifiers that aren't tag searches. Their values are literal text.
const FIELDS: Record<string, PredicateType> = {
  title: 'title',
  comment: 'description',
  description: 'description',
  path: 'path',
  hash: 'hash',
  in: 'category',
  orientation: 'orientation',
  faces: 'faces',
  dupe: 'dupe',
};
const FIELD_NAMES: Partial<Record<PredicateType, string>> = {
  title: 'title',
  description: 'comment',
  path: 'path',
  hash: 'hash',
  category: 'in',
  orientation: 'orientation',
  faces: 'faces',
  dupe: 'dupe',
};

const SHORT_WORDS = new Set(
  'a an ai to the and so on small big huge gigantic'.split(' ')
);
// The wiki's own examples (9s, 2b, ex, ox) treat any one or two letters as a
// short word. Not for other scripts, where two characters are a whole word.
const isShort = (w: string) =>
  SHORT_WORDS.has(w.toLowerCase()) || /^[\x21-\x7e]{1,2}$/.test(w);

/** How names are compared: any case, _ for space. */
export const fold = (s: string) => s.toLowerCase().replace(/_/g, ' ');

/** Every tag under its name as typed loosely: any case, _ for space. */
export function tagLabelIndex(labels: string[]): Map<string, string[]> {
  const index = new Map<string, string[]>();
  labels.forEach((label) => {
    const key = fold(label);
    const same = index.get(key);
    if (same) same.push(label);
    else index.set(key, [label]);
  });
  return index;
}

interface Char {
  c: string;
  quoted: boolean;
}
interface Token {
  start: number;
  end: number;
  chars: Char[];
}

const isQuote = (c: string) => c === '"' || c === '“' || c === '”';

function tokenize(text: string): Token[] {
  const tokens: Token[] = [];
  let token: Token | null = null;
  let quoted = false;
  // Straight quotes, the ones this file writes, are closed by straight ones
  // only, so a name with curly quotes in it can be written too.
  let curly = false;
  const closes = (c: string) => c === '"' || (curly && isQuote(c));
  for (let i = 0; i < text.length; i += 1) {
    const c = text[i];
    if (!quoted && (/\s/.test(c) || c === ',')) {
      token = null;
      continue;
    }
    if (!token) {
      token = { start: i, end: i, chars: [] };
      tokens.push(token);
    }
    if (quoted ? closes(c) : isQuote(c)) {
      if (quoted && i + 1 < text.length && closes(text[i + 1])) {
        token.chars.push({ c: '"', quoted: true });
        i += 1;
      } else {
        quoted = !quoted;
        curly = c !== '"';
      }
    } else {
      token.chars.push({ c, quoted });
    }
    token.end = i + 1;
  }
  return tokens;
}

interface Parsed {
  start: number;
  end: number;
  exclude: boolean;
  any: boolean;
  /** Set for title:, path: and the like. */
  field?: PredicateType;
  /** A tag search, from tag: (no namespace) or people: */
  tagsOnly: boolean;
  namespace?: string;
  exact: boolean;
  /** No operator, qualifier or quote: takes part in joining short words. */
  bare: boolean;
  quoted: boolean;
  value: string;
}

const str = (chars: Char[]) => chars.map((x) => x.c).join('');

function parseToken(token: Token, ctx: LineContext): Parsed {
  let { chars } = token;
  const out: Parsed = {
    start: token.start,
    end: token.end,
    exclude: false,
    any: false,
    tagsOnly: false,
    exact: false,
    bare: false,
    quoted: chars.some((x) => x.quoted),
    value: '',
  };
  let ops = 0;
  while (
    ops < chars.length &&
    !chars[ops].quoted &&
    (chars[ops].c === '-' || chars[ops].c === '~')
  ) {
    if (chars[ops].c === '-') out.exclude = true;
    else out.any = true;
    ops += 1;
  }
  // An excluded term can't also be one of the alternatives.
  if (out.exclude) out.any = false;
  chars = chars.slice(ops);

  let qualified = false;
  const colon = chars.findIndex((x) => x.c === ':' && !x.quoted);
  if (colon > 0) {
    const name = fold(str(chars.slice(0, colon)));
    const category = (n: string) => ctx.categories.find((x) => fold(x) === n);
    if (name === 'tag') {
      qualified = true;
    } else if (Object.prototype.hasOwnProperty.call(FIELDS, name)) {
      qualified = true;
      out.field = FIELDS[name];
    } else {
      out.namespace = category(name) ?? category(SHORT_NAMES[name] ?? '');
      qualified = out.namespace !== undefined;
    }
    if (qualified) {
      out.tagsOnly = !out.field;
      chars = chars.slice(colon + 1);
    }
  }
  // The viewer's older spelling of an exact tag.
  if (!qualified && chars[0]?.c === '#' && !chars[0].quoted && chars.length > 1) {
    out.exact = true;
    chars = chars.slice(1);
  }

  // Pasted tabs and line breaks: no name is written with them. Other odd
  // spaces stay, since Japanese names do have the full-width one.
  if (out.field !== 'path') {
    chars = chars.map((x) => (/[\t\r\n]/.test(x.c) ? { ...x, c: ' ' } : x));
  }
  if (out.field) {
    out.value = str(chars).trim();
    return out;
  }

  let last = chars[chars.length - 1];
  if (last && !last.quoted && last.c === '$') {
    out.exact = true;
    while (last && !last.quoted && last.c === '$') {
      chars = chars.slice(0, -1);
      last = chars[chars.length - 1];
    }
  }
  let dollars = 0;
  while (dollars < chars.length) {
    const x = chars[chars.length - 1 - dollars];
    if (!x.quoted || x.c !== '$') break;
    dollars += 1;
  }
  if (dollars > 0) {
    if (dollars % 2 === 1) out.exact = true;
    chars = chars.slice(0, chars.length - Math.ceil(dollars / 2));
  }
  // A plain term already matches whatever follows it, so a wildcard at its end
  // changes nothing, and elsewhere it isn't allowed. It does show that two
  // letters are the start of a word, not a short word of their own.
  const wildcard =
    !!last &&
    !last.quoted &&
    (last.c === '*' || last.c === '%') &&
    chars.length > 2;
  chars = chars.filter((x) => x.quoted || (x.c !== '*' && x.c !== '%'));
  out.value = str(chars).trim();
  if (wildcard && out.value.length >= 2) out.quoted = true;
  out.bare = !qualified && !out.exact && !out.quoted && ops === 0;
  return out;
}

// E-Hentai's short-word rule. Small words would match half the library on
// their own, so they join the plain word after them, or else the one before;
// if nothing but short words is left they become one phrase.
function joinShortWords(parsed: Parsed[]): { terms: Parsed[]; changed: boolean } {
  const terms: Parsed[] = [];
  let changed = false;
  const join = (group: Parsed[]): Parsed => ({
    ...group[0],
    end: group[group.length - 1].end,
    value: group.map((x) => x.value).join(' '),
    // Settled: the joined term must not be read as a short word again.
    quoted: true,
  });
  let i = 0;
  while (i < parsed.length) {
    if (!parsed[i].bare) {
      terms.push(parsed[i]);
      i += 1;
      continue;
    }
    const run: Parsed[] = [];
    let shorts: Parsed[] = [];
    for (; i < parsed.length && parsed[i].bare; i += 1) {
      shorts.push(parsed[i]);
      if (!isShort(parsed[i].value)) {
        if (shorts.length > 1) changed = true;
        run.push(shorts.length > 1 ? join(shorts) : shorts[0]);
        shorts = [];
      }
    }
    if (shorts.length > 0) {
      const previous = run.pop();
      const group = previous ? [previous, ...shorts] : shorts;
      if (group.length > 1) changed = true;
      run.push(group.length > 1 ? join(group) : group[0]);
    }
    terms.push(...run);
  }
  // One left alone, or one behind a namespace or an operator, is an exact tag.
  return {
    terms: terms.map((t) => {
      if (t.field || t.exact || t.quoted || !isShort(t.value)) return t;
      changed = true;
      return { ...t, exact: true };
    }),
    changed,
  };
}

function toPredicate(t: Parsed, ctx: LineContext): Predicate {
  const base = { exclude: t.exclude, ...(t.any ? { any: true } : {}) };
  const ns = t.namespace ? { namespace: t.namespace } : {};
  if (t.field) {
    let { value } = t;
    if (t.field === 'category') {
      value = ctx.categories.find((x) => fold(x) === fold(value)) ?? value;
    } else if (['orientation', 'faces', 'dupe'].includes(t.field)) {
      value = value.toLowerCase();
    }
    return { type: t.field, value, ...base };
  }
  if (t.exact) {
    // Resolved to the tag's real spelling here, because an exact tag is also
    // an ACTIVE tag: dropping a file into the view applies it, and a spelling
    // that isn't a tag would create one.
    const same = ctx.labels?.get(fold(t.value)) ?? [];
    let value: string | undefined;
    if (same.includes(t.value)) value = t.value;
    else if (same.length === 1) [value] = same;
    return value === undefined
      ? { type: 'tag', value: t.value, ...base, ...ns, unresolved: true }
      : { type: 'tag', value, ...base, ...ns };
  }
  if (t.tagsOnly) return { type: 'tagword', value: t.value, ...base, ...ns };
  return { type: 'term', value: t.value, ...base };
}

export function parseLine(
  text: string,
  ctx: LineContext
): { terms: LineTerm[]; notices: string[] } {
  const parsed = tokenize(text)
    .map((token) => parseToken(token, ctx))
    .filter((t) => t.value !== '');
  const { terms: joined, changed } = joinShortWords(parsed);
  const seen = new Set<string>();
  const terms: LineTerm[] = [];
  joined.forEach((t) => {
    const predicate = toPredicate(t, ctx);
    const key = predicateKey(predicate);
    if (seen.has(key)) return;
    seen.add(key);
    terms.push({ start: t.start, end: t.end, predicate });
  });
  return {
    terms,
    notices: changed
      ? [`Searched as ${lineFromPredicates(terms.map((t) => t.predicate))}`]
      : [],
  };
}

// ---- Writing ----

// Plain enough to stand without quotes. Anything else is quoted, which is
// always safe.
const isPlain = (s: string) => /^[\p{L}\p{N}][\p{L}\p{N}_.'()-]*$/u.test(s);
const quote = (s: string) => `"${s.replace(/"/g, '""')}"`;
const doubleDollars = (s: string) => s.replace(/\$+$/, (d) => d + d);

/** An exact tag, as suggestions and tag clicks write it. */
export function exactTerm(
  label: string,
  opts: { any?: boolean; exclude?: boolean; namespace?: string } = {}
): string {
  return lineFromPredicates([
    {
      type: 'tag',
      value: label,
      exclude: !!opts.exclude,
      any: opts.any,
      namespace: opts.namespace,
    },
  ]);
}

function writeTerm(p: Predicate): string {
  let op = '';
  if (p.exclude) op = '-';
  else if (p.any) op = '~';
  const field = FIELD_NAMES[p.type];
  if (field) {
    const value = p.type === 'category' ? p.value.toLowerCase() : p.value;
    return `${op}${field}:${isPlain(value) ? value : quote(value)}`;
  }
  let name = '';
  if (p.namespace) {
    const ns = p.namespace.toLowerCase();
    name = `${isPlain(ns) ? ns : quote(ns)}:`;
  } else if (p.type === 'tagword') {
    name = 'tag:';
  }
  if (p.type === 'tag') {
    return isPlain(p.value)
      ? `${op}${name}${p.value}$`
      : `${op}${name}${quote(`${doubleDollars(p.value)}$`)}`;
  }
  return isPlain(p.value) && !isShort(p.value)
    ? `${op}${name}${p.value}`
    : `${op}${name}${quote(doubleDollars(p.value))}`;
}

/** The line that searches for these; similarity chips have no text form. */
export function lineFromPredicates(predicates: Predicate[]): string {
  return predicates
    .filter((p) => p.value && !isSimilarityPredicate(p))
    .map(writeTerm)
    .join(' ');
}

/** The line of a search: as it was typed, or written from its predicates. */
export function lineText(query: Query): string {
  return query.text ?? lineFromPredicates(query.predicates);
}

// ---- Typing ----

const MAX_PHRASE_WORDS = 4;

/** What is being typed at the caret, or null where nothing can finish it. */
export function termAt(
  text: string,
  caret: number,
  ctx: LineContext
): TermAt | null {
  const tokens = tokenize(text);
  const index = tokens.findIndex((t) => t.start <= caret && caret <= t.end);
  if (index < 0) return null;
  const t = parseToken(tokens[index], ctx);
  const field =
    t.field === 'category' || t.field === 'orientation' ? t.field : undefined;
  if (!field && (t.field || !t.value)) return null;
  const phrases: TermAt['phrases'] = [];
  if (t.bare) {
    let word = t.value;
    for (let i = index - 1; i >= 0 && index - i < MAX_PHRASE_WORDS; i -= 1) {
      const before = parseToken(tokens[i], ctx);
      if (!before.bare || !before.value) break;
      word = `${before.value} ${word}`;
      phrases.unshift({ start: before.start, word });
    }
  }
  return {
    start: t.start,
    end: t.end,
    word: t.value,
    ...(t.exclude ? { exclude: true } : {}),
    ...(t.any ? { any: true } : {}),
    ...(t.namespace ? { namespace: t.namespace } : {}),
    ...(field ? { field } : {}),
    ...(t.exact ? { exact: true } : {}),
    phrases,
  };
}

/** Put a finished term in place of a part of the line. */
export function replaceTerm(
  text: string,
  range: { start: number; end: number },
  term: string
): { text: string; caret: number } {
  const after = text.slice(range.end);
  const next = `${text.slice(0, range.start)}${term}${after || ' '}`;
  return { text: next, caret: range.start + term.length + 1 };
}
