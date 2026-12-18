// The search line inside the state machine: one combining rule, old sessions,
// and unrun text.
const mockSetSessionValues = jest.fn();
const mockSetSessionValue = jest.fn();
const mockClearSessionKeys = jest.fn();
const mockGetSessionValue = jest.fn(() => null);

jest.mock('../renderer/hooks/useSessionStore', () => ({
  initSessionStore: jest.fn().mockResolvedValue({}),
  getSessionValue: mockGetSessionValue,
  setSessionValue: mockSetSessionValue,
  setSessionValues: mockSetSessionValues,
  clearSessionKeys: mockClearSessionKeys,
  flushSession: jest.fn(),
  hasPersistedLibrary: jest.fn(() => false),
  hasPersistedTags: jest.fn(() => false),
  hasPersistedQuery: jest.fn(() => false),
}));

const mockInvoke = jest.fn();
const mockLoadMediaByQuery = jest.fn();

jest.mock('../renderer/platform', () => ({
  invoke: mockInvoke,
  send: jest.fn(),
  on: jest.fn(() => () => {}),
  isElectron: true,
  mediaServerBase: 'http://localhost:10111',
  capabilities: {
    fileSystemAccess: true,
    clipboard: true,
    windowControls: true,
    autoUpdate: true,
    shutdown: true,
  },
  appArgs: {
    filePath: '/test/folder',
    // 'web' skips the post-load-db fetch to the media server's /config
    dbPath: 'web',
    appUserData: '/test/userData',
  },
  store: {
    get: (_k: string, d: any) => d,
    set: jest.fn(),
    getMany: (pairs: [string, any][]) =>
      Object.fromEntries(pairs.map(([k, def]) => [k, def])),
  },
  sessionStore: {
    get: jest.fn(),
    set: jest.fn(),
    getAll: jest.fn(),
    setMany: jest.fn(),
    clear: jest.fn(),
    clearKeys: jest.fn(),
    flush: jest.fn(),
  },
  loadMediaByQuery: mockLoadMediaByQuery,
  loadMediaFromDB: jest.fn(),
  loadMediaByDescriptionSearch: jest.fn(),
  fetchMediaPreview: jest.fn(),
  fetchTagPreview: jest.fn(),
  fetchTagCount: jest.fn(),
  listThumbnails: jest.fn(),
  regenerateThumbnail: jest.fn(),
  loadDuplicatesByPath: jest.fn(),
  mergeDuplicatesByPath: jest.fn(),
  getGifMetadata: jest.fn(),
  mediaUrl: (p: string) => p,
  hlsUrl: null,
  transcript: { loadTranscript: jest.fn(), modifyTranscript: jest.fn() },
}));

import { interpret } from 'xstate';
import { libraryMachine } from '../renderer/state';
import { discardDraft, editLine, setLineContext, shownLine } from '../renderer/query/line-draft';
import { hasPersistedLibrary, hasPersistedQuery } from '../renderer/hooks/useSessionStore';

const FS_LIBRARY = [
  { path: '/test/folder/a.jpg', mtimeMs: 0 },
  { path: '/test/folder/b.jpg', mtimeMs: 0 },
];

const stateName = (value: any): string | null => {
  const lib = value?.library;
  if (typeof lib === 'string') return lib;
  if (lib && typeof lib === 'object') return Object.keys(lib)[0] ?? null;
  return null;
};

function waitFor(
  service: any,
  predicate: (state: any) => boolean,
  label: string
): Promise<void> {
  return new Promise((resolve, reject) => {
    const timeout = setTimeout(
      () => reject(new Error(`timed out waiting for ${label}`)),
      4000
    );
    if (predicate(service.state)) {
      clearTimeout(timeout);
      resolve();
      return;
    }
    const sub = service.subscribe((state: any) => {
      if (predicate(state)) {
        clearTimeout(timeout);
        sub.unsubscribe();
        resolve();
      }
    });
  });
}

const inState = (name: string) => (state: any) =>
  stateName(state.value) === name;

const tag = (value: string, extra = {}) => ({ type: 'tag', value, exclude: false, ...extra });
const chip = { type: 'visual', value: 'cats', exclude: false };

beforeEach(() => {
  discardDraft();
  setLineContext([{ label: 'People' }], ['a', 'b', 'c'].map((label) => ({ label })));
  mockGetSessionValue.mockImplementation(() => null);
  mockInvoke.mockImplementation(async (channel: string) => {
    if (channel === 'load-db') return { dbPath: '/test/db' };
    if (channel === 'load-files') return { library: FS_LIBRARY, cursor: 0 };
    return null;
  });
  mockLoadMediaByQuery.mockReset();
  mockLoadMediaByQuery.mockImplementation(async () => ({ library: FS_LIBRARY, cursor: 0 }));
});

async function start(filteringMode = 'AND') {
  const service = interpret(libraryMachine).start();
  await waitFor(service, inState('loadedFromFS'), 'loadedFromFS');
  service.send({ type: 'CHANGE_SETTING', data: { filteringMode } });
  return service;
}
const loaded = (service: any) => waitFor(service, inState('loadedFromDB'), 'loadedFromDB');
const query = (service: any) => service.state.context.query;

it.each(['AND', 'OR', 'EXCLUSIVE'])('searches with the line rules in %s click mode', async (mode) => {
  const service = await start(mode);
  service.send({ type: 'APPLY_QUERY_STATE', data: { text: 'a$ b$', predicates: [tag('a'), tag('b')] } });
  await loaded(service);
  expect(mockLoadMediaByQuery.mock.calls.at(-1).slice(0, 2)).toEqual([[tag('a'), tag('b')], 'LINE']);
  expect(query(service).text).toBe('a$ b$');
  expect(service.state.context.dbQuery.tags).toEqual(['a', 'b']);
  service.stop();
});

it('a click from the folder view searches with the line rules too', async () => {
  const service = await start('OR');
  service.send({ type: 'SET_QUERY_TAG', data: { tag: 'a' } });
  await loaded(service);
  expect(mockLoadMediaByQuery.mock.calls.at(-1).slice(0, 2)).toEqual([[tag('a', { any: true })], 'LINE']);
  service.stop();
});

it('a click runs the text typed before it', async () => {
  const service = await start();
  editLine(query(service), 'a$ b', 4);
  service.send({ type: 'SET_QUERY_TAG', data: { tag: 'c' } });
  await loaded(service);
  expect(query(service).predicates).toEqual([tag('a'), tag('c')]);
  expect(service.state.context.dbQuery.tags).toEqual(['a', 'c']);
  expect(shownLine(query(service))).toMatchObject({ text: 'a$ c$', dirty: false });
  service.stop();
});

it('search by meaning keeps the line in Exclusive mode, find-similar replaces it', async () => {
  const service = await start('EXCLUSIVE');
  service.send({ type: 'APPLY_QUERY_STATE', data: { text: 'a$', predicates: [tag('a')] } });
  await loaded(service);
  service.send({ type: 'ADD_PREDICATE', data: { predicate: chip, keepLine: true } });
  await loaded(service);
  expect(query(service)).toEqual({ text: 'a$', predicates: [tag('a'), chip] });
  service.send({ type: 'ADD_PREDICATE', data: { predicate: { ...chip, value: 'dogs' } } });
  await loaded(service);
  expect(query(service).predicates).toEqual([{ ...chip, value: 'dogs' }]);
  service.stop();
});

it('search by meaning leaves unrun text alone: the box is showing the description', async () => {
  const service = await start();
  service.send({ type: 'APPLY_QUERY_STATE', data: { text: 'a$', predicates: [tag('a')] } });
  await loaded(service);
  editLine(query(service), 'a$ b$', 5);
  service.send({ type: 'ADD_PREDICATE', data: { predicate: chip, keepLine: true } });
  await loaded(service);
  expect(query(service).predicates).toEqual([tag('a'), chip]);
  expect(shownLine(query(service))).toMatchObject({ text: 'a$ b$', dirty: true });
  service.stop();
});

it('a cancelled search leaves its text in the box', async () => {
  const service = await start();
  mockLoadMediaByQuery.mockImplementation(() => new Promise(() => undefined));
  editLine(query(service), 'a$ b$', 5);
  service.send({ type: 'APPLY_QUERY_STATE', data: { text: 'a$ b$', predicates: [tag('a'), tag('b')] } });
  service.send({ type: 'CANCEL_QUERY' });
  await waitFor(service, inState('loadedFromFS'), 'loadedFromFS');
  expect(query(service).predicates).toEqual([]);
  expect(shownLine(query(service))).toMatchObject({ text: 'a$ b$', dirty: true });
  service.stop();
});

describe('a session saved before the search line', () => {
  const restore = async (predicates: any[]) => {
    (hasPersistedLibrary as jest.Mock).mockReturnValue(true);
    (hasPersistedQuery as jest.Mock).mockReturnValue(true);
    mockGetSessionValue.mockImplementation(((key: string) =>
      key === 'query'
        ? { dbQuery: { tags: [] }, query: { predicates }, mostRecentTag: '', mostRecentCategory: '', textFilter: '' }
        : null) as any);
    // Without a file argument the machine goes to the saved session.
    const machine = libraryMachine.withContext({
      ...(libraryMachine.context as any),
      initialFile: '',
    });
    const service = interpret(machine).start();
    await loaded(service);
    return service;
  };
  afterEach(() => {
    (hasPersistedLibrary as jest.Mock).mockReturnValue(false);
    (hasPersistedQuery as jest.Mock).mockReturnValue(false);
  });

  it('becomes a line', async () => {
    const service = await restore([tag('a', { join: 'OR' }), tag('b', { join: 'OR' })]);
    expect(query(service).predicates).toEqual([tag('a', { any: true }), tag('b', { any: true })]);
    expect(service.state.context.toasts).toEqual([]);
    service.stop();
  });

  it('says so when the line only comes close', async () => {
    const service = await restore([
      tag('a', { join: 'AND' }), tag('b', { join: 'AND' }), tag('c', { join: 'OR' }),
    ]);
    expect(service.state.context.toasts).toHaveLength(1);
    expect(service.state.context.toasts[0].message).toContain('a$ ~b$ ~c$');
    service.stop();
  });
});
