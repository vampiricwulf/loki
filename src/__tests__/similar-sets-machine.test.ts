/**
 * Grouping look-alikes changes which items are listed, so every change of it
 * has to keep the picture on screen, or its nearest relative, under the cursor.
 */

jest.mock('../renderer/hooks/useSessionStore', () => ({
  initSessionStore: jest.fn().mockResolvedValue({}),
  getSessionValue: jest.fn(() => null),
  setSessionValue: jest.fn(),
  setSessionValues: jest.fn(),
  clearSessionKeys: jest.fn(),
  flushSession: jest.fn(),
  hasPersistedLibrary: jest.fn(() => false),
  hasPersistedTextFilter: jest.fn(() => false),
  hasPersistedTags: jest.fn(() => false),
  hasPersistedQuery: jest.fn(() => false),
}));

const mockInvoke = jest.fn();

jest.mock('../renderer/platform', () => ({
  invoke: mockInvoke,
  send: jest.fn(),
  on: jest.fn(() => () => undefined),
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
// eslint-disable-next-line import/first
import { libraryMachine } from '../renderer/state';

// eslint-disable-next-line import/first
import { currentItem, libraryView } from '../renderer/library-view';

const SETS = {
  runAt: 1,
  threshold: 98,
  sets: [['/t/k-big.png', '/t/b-mid.png', '/t/y-small.png']],
};
const FILES = [
  '/t/a.png',
  '/t/b-mid.png',
  '/t/c.png',
  '/t/k-big.png',
  '/t/y-small.png',
  '/t/z.png',
].map((path) => ({ path, mtimeMs: 0 }));

async function start(sets: unknown = SETS) {
  mockInvoke.mockImplementation((channel: string) =>
    channel === 'load-files'
      ? Promise.resolve({ library: FILES, cursor: 0 })
      : Promise.resolve(undefined)
  );
  const service = interpret(
    libraryMachine.withContext({
      ...(libraryMachine.context as any),
      canWrite: true,
    })
  ).start();
  for (let i = 0; i < 100; i += 1) {
    if (service.state.matches({ library: 'loadedFromFS' })) break;
    // eslint-disable-next-line no-await-in-loop
    await new Promise((r) => setTimeout(r, 10));
  }
  expect(service.state.context.library).toHaveLength(6);
  if (sets) service.send({ type: 'SIMILAR_SETS_LOADED', data: sets });
  return service;
}
const on = (service: any) => currentItem(service.state.context)?.path;
const listed = (service: any) =>
  libraryView(service.state.context).map((i) => i.path);
const goTo = (service: any, p: string) =>
  service.send('SET_CURSOR', { idx: listed(service).indexOf(p) });

describe('grouping similar files in the state machine', () => {
  test('sets that arrive later keep the open picture open', async () => {
    const service = await start(null);
    goTo(service, '/t/z.png');
    service.send({ type: 'SIMILAR_SETS_LOADED', data: SETS });
    expect(listed(service)).toEqual([
      '/t/a.png',
      '/t/c.png',
      '/t/k-big.png',
      '/t/z.png',
    ]);
    expect(on(service)).toBe('/t/z.png');
  });

  test('an open picture that becomes hidden hands over to its set', async () => {
    const service = await start(null);
    goTo(service, '/t/b-mid.png');
    service.send({ type: 'SIMILAR_SETS_LOADED', data: SETS });
    expect(on(service)).toBe('/t/k-big.png');
  });

  test('switching grouping off and on stays on the picture', async () => {
    const service = await start();
    goTo(service, '/t/z.png');
    service.send('CHANGE_SETTING', { data: { groupSimilar: false } });
    expect(listed(service)).toHaveLength(6);
    expect(on(service)).toBe('/t/z.png');
    service.send('CHANGE_SETTING', { data: { groupSimilar: true } });
    expect(on(service)).toBe('/t/z.png');
  });

  test('deleting the file shown brings up the next sharpest', async () => {
    const service = await start();
    goTo(service, '/t/k-big.png');
    service.send('DELETE_FILE', { data: { path: '/t/k-big.png' } });
    expect(listed(service)).toEqual([
      '/t/a.png',
      '/t/b-mid.png',
      '/t/c.png',
      '/t/z.png',
    ]);
    expect(on(service)).toBe('/t/b-mid.png');
    expect(mockInvoke).toHaveBeenCalledWith('delete-file', ['/t/k-big.png']);
    expect(service.state.context.preserveScrollFromLoadId).toBeTruthy();
  });

  test('deleting the last item listed lands on the one before', async () => {
    const service = await start();
    goTo(service, '/t/z.png');
    service.send('DELETE_FILE', { data: { path: '/t/z.png' } });
    expect(on(service)).toBe('/t/k-big.png');
  });

  test('merged and forgotten files keep the picture too', async () => {
    const service = await start();
    goTo(service, '/t/c.png');
    service.send('REMOVE_MERGED_FILES', {
      data: { paths: ['/t/a.png', '/t/y-small.png'] },
    });
    expect(on(service)).toBe('/t/c.png');
    service.send('FORGET_FILE', { data: { path: '/t/k-big.png' } });
    expect(on(service)).toBe('/t/c.png');
    expect(listed(service)).toEqual(['/t/b-mid.png', '/t/c.png', '/t/z.png']);
  });

  test('a link to a hidden file lands on its set', async () => {
    const service = await start();
    service.send('RESET_CURSOR', {
      currentItem: { path: '/t/y-small.png' },
      reveal: true,
    });
    expect(on(service)).toBe('/t/k-big.png');
    service.send('SET_CURSOR', { idx: 0 });
    service.send('REVEAL_NEW_MEDIA', { paths: ['/t/b-mid.png'] });
    expect(on(service)).toBe('/t/k-big.png');
    expect(service.state.context.library).toHaveLength(6);
  });
});

// The saved place is an index into the grouped list, and the groups load
// after the library is back.
test('a restart reopens the picture that was open', async () => {
  const session = jest.requireMock('../renderer/hooks/useSessionStore');
  session.setSessionValue.mockClear();
  const service = await start();
  goTo(service, '/t/k-big.png');
  const saved = session.setSessionValue.mock.calls
    .filter(([key]: [string]) => key === 'cursor')
    .pop()[1];
  expect(saved).toMatchObject({ cursor: 2, path: '/t/k-big.png' });

  session.hasPersistedLibrary.mockReturnValue(true);
  session.getSessionValue.mockImplementation((key: string) =>
    key === 'library'
      ? { library: FILES, initialFile: '/t' }
      : key === 'cursor'
      ? saved
      : null
  );
  const platform = jest.requireMock('../renderer/platform');
  const { filePath } = platform.appArgs;
  platform.appArgs.filePath = '';
  try {
    const again = interpret(
      libraryMachine.withContext({
        ...(libraryMachine.context as any),
        initialFile: '',
        library: [],
      })
    ).start();
    await new Promise((r) => setTimeout(r, 50));
    expect(again.state.value).toMatchObject({ library: { loadedFromFS: 'idle' } });
    expect(again.state.context.library).toHaveLength(6);
    expect(on(again)).toBe('/t/k-big.png');
    again.send({ type: 'SIMILAR_SETS_LOADED', data: SETS });
    expect(on(again)).toBe('/t/k-big.png');
  } finally {
    platform.appArgs.filePath = filePath;
    session.hasPersistedLibrary.mockReturnValue(false);
    session.getSessionValue.mockReturnValue(null);
  }
});

test('refreshing the folder keeps the picture', async () => {
  const service = await start();
  goTo(service, '/t/z.png');
  mockInvoke.mockImplementation(() =>
    Promise.resolve({
      added: [{ path: '/t/0.png', mtimeMs: 0 }],
      removed: ['/t/a.png'],
    })
  );
  service.send('REFRESH_LIBRARY');
  await new Promise((r) => setTimeout(r, 50));
  expect(listed(service)).toEqual([
    '/t/0.png',
    '/t/c.png',
    '/t/k-big.png',
    '/t/z.png',
  ]);
  expect(on(service)).toBe('/t/z.png');
});
