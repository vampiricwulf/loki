/** @jest-environment node */
import { indexedSearch, resetIndexedSearch } from '../renderer/indexed-search';

const query = {
  base: 'http://server',
  token: 'key',
  library: 'D:\\lib.sqlite',
  predicates: [{ type: 'tag', value: 'sky', exclude: false }] as any,
  mode: 'LINE',
};

let health: () => Promise<Response>;
let search: (init: RequestInit) => Promise<Response>;
let asked: string[];
const json = (body: unknown, status = 200) =>
  Promise.resolve(new Response(JSON.stringify(body), { status }));
const ask = (signal = new AbortController().signal) =>
  indexedSearch({ ...query, signal });
const settle = () =>
  new Promise((r) => {
    setTimeout(r, 5);
  });

beforeEach(() => {
  resetIndexedSearch();
  asked = [];
  health = () => json({ features: ['line-search', 'indexed-search'] });
  search = () => json([{ path: 'a' }]);
  global.fetch = jest.fn((url: any, init: any) => {
    asked.push(String(url).replace('http://server', ''));
    return String(url).endsWith('/health') ? health() : search(init);
  }) as any;
});

test('asks the server once it is known to be there, without waiting to find out', async () => {
  await expect(ask()).resolves.toBeNull();
  await settle();
  let sent: any;
  search = (init) => {
    sent = init;
    return json([{ path: 'a' }]);
  };
  await expect(ask()).resolves.toEqual([{ path: 'a' }]);
  expect(asked).toEqual(['/health', '/api/media/query']);
  expect(JSON.parse(sent.body)).toEqual({
    predicates: query.predicates,
    mode: 'LINE',
    library: 'D:\\lib.sqlite',
  });
  expect(sent.headers.Authorization).toBe('Bearer key');
});

test('an older server is never asked: it would search whatever library it has open', async () => {
  health = () => json({ features: ['line-search'] });
  await ask();
  await settle();
  await expect(ask()).resolves.toBeNull();
  expect(asked).not.toContain('/api/media/query');
});

test.each([
  ['another library, or not in the index', () => json('no', 409)],
  ['not signed in', () => json('no', 401)],
  ['stopped', () => Promise.reject(new TypeError('Failed to fetch'))],
  ['an answer cut short', () => Promise.resolve(new Response('[{"path"'))],
])('searches locally when the server says: %s', async (_name, answer) => {
  await ask();
  await settle();
  search = answer;
  await expect(ask()).resolves.toBeNull();
});

test('searches locally when the server takes too long to start answering', async () => {
  await ask();
  await settle();
  jest.useFakeTimers();
  search = (init) =>
    new Promise((_, reject) => {
      init.signal!.addEventListener('abort', () => reject(new Error('abort')));
    });
  const result = ask();
  await jest.advanceTimersByTimeAsync(3000);
  await expect(result).resolves.toBeNull();
  jest.useRealTimers();
});

test('a cancelled search ends instead of starting again locally', async () => {
  await ask();
  await settle();
  const controller = new AbortController();
  search = (init) =>
    new Promise((_, reject) => {
      init.signal!.addEventListener('abort', () => reject(new Error('abort')));
    });
  const result = ask(controller.signal);
  controller.abort();
  await expect(result).rejects.toThrow();
});

test('needs a key and a library', async () => {
  await expect(
    indexedSearch({
      ...query,
      token: null,
      signal: new AbortController().signal,
    })
  ).resolves.toBeNull();
  expect(asked).toEqual([]);
});
