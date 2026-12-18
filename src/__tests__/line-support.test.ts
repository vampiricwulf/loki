import { TextEncoder } from 'util';
import { buildJobQuery } from '../renderer/components/controls/context-query';
import {
  ensureJobSupported,
  ensureLineSearch,
  LineSearchUnsupportedError,
  needsLineSearch,
  resetLineSupport,
} from '../renderer/line-support';
import type { Predicate } from '../renderer/query/types';

const p = (type: Predicate['type'], value: string, extra: Partial<Predicate> = {}): Predicate => ({
  type,
  value,
  exclude: false,
  ...extra,
});
const decode = (q: string) => {
  const m = /^line:"([A-Za-z0-9_-]+)"$/.exec(q);
  expect(m).not.toBeNull();
  return JSON.parse(Buffer.from(m![1], 'base64url').toString('utf8'));
};
const job = (query: string) =>
  `autotag --query64=${Buffer.from(query, 'utf8').toString('base64')}`;
const health = (body: unknown) =>
  jest.fn(async () => ({ ok: true, json: async () => body })) as any;

// jsdom has neither of these.
(global as any).TextEncoder = (global as any).TextEncoder || TextEncoder;
if (typeof (AbortSignal as any).timeout !== 'function') {
  (AbortSignal as any).timeout = () => new AbortController().signal;
}

beforeEach(() => resetLineSupport());

describe('buildJobQuery', () => {
  it('keeps the plain job syntax for plain tags, which every server knows', () => {
    expect(buildJobQuery([p('tag', 'a'), p('tag', 'b', { exclude: true })], 'AND')).toBe(
      '(tag:"a" AND NOT tag:"b")'
    );
  });

  it('sends a line search whole, with values untouched', () => {
    const preds = [
      p('term', 'héllo "w*rld" 100%'),
      p('tag', 'b', { any: true, namespace: 'people' }),
      p('path', 'D:\\a b\\', { exclude: true }),
    ];
    expect(decode(buildJobQuery(preds, 'AND'))).toEqual([
      { type: 'term', value: 'héllo "w*rld" 100%' },
      { type: 'tag', value: 'b', any: true, namespace: 'people' },
      { type: 'path', value: 'D:\\a b\\', exclude: true },
    ]);
  });

  it('leaves similarity chips out, as before', () => {
    expect(decode(buildJobQuery([p('term', 'a'), p('visual', 'cats')], 'AND'))).toEqual([
      { type: 'term', value: 'a' },
    ]);
  });

  it.each([
    [p('term', 'a')],
    [p('tagword', 'a')],
    [p('title', 'a')],
    [p('tag', 'a', { any: true })],
    [p('tag', 'a', { namespace: 'x' })],
    [p('tag', 'a', { unresolved: true })],
  ])('%j needs a server that knows line searches', (pred) => {
    expect(needsLineSearch([p('tag', 'z'), pred])).toBe(true);
  });
});

describe('ensureJobSupported', () => {
  const line = buildJobQuery([p('term', 'a')], 'AND');

  it('does not ask about jobs without a line search', async () => {
    global.fetch = health({});
    await ensureJobSupported('http://s', 'autotag "D:\\a.jpg"');
    await ensureJobSupported('http://s', job('tag:"a"'));
    expect(global.fetch).not.toHaveBeenCalled();
  });

  it('refuses on a server that would run it on the whole library', async () => {
    global.fetch = health({ status: 'healthy', version: '2.40.0' });
    await expect(ensureJobSupported('http://s', job(line))).rejects.toThrow(
      LineSearchUnsupportedError
    );
  });

  it('finds the line search among other conditions', async () => {
    global.fetch = health({});
    await expect(
      ensureJobSupported('http://s', job(`${line} tagcount:<3`))
    ).rejects.toThrow(/update the media server/i);
  });

  it('remembers a server that supports it, and asks an old one again', async () => {
    global.fetch = health({});
    await expect(ensureLineSearch('http://s')).rejects.toThrow();
    const ok = health({ features: ['line-search'] });
    global.fetch = ok;
    await ensureLineSearch('http://s');
    await ensureLineSearch('http://s');
    expect(ok).toHaveBeenCalledTimes(1);
  });
});
