import { act, fireEvent, render } from '@testing-library/react';
import { indexSimilarSets } from '../renderer/similar-sets';
import { storedSimilar } from '../renderer/components/detail/similar-bar-items';

const mockSend = jest.fn();
const mockContext: any = {};
jest.mock('@xstate/react', () => ({
  useSelector: (_s: unknown, selector: any) =>
    selector({ context: mockContext }),
}));
jest.mock('../renderer/state', () => ({
  __esModule: true,
  GlobalStateContext: jest
    .requireActual('react')
    .createContext({ libraryService: { send: mockSend } }),
}));
jest.mock('../renderer/platform', () => ({
  __esModule: true,
  mediaServerBase: 'http://server',
}));
jest.mock('../renderer/components/media-viewers/image', () => ({
  __esModule: true,
  Image: ({ path }: { path: string }) => <img alt={path} />,
}));
jest.mock('../renderer/components/media-viewers/video', () => ({
  __esModule: true,
  Video: ({ path, cache }: { path: string; cache: string }) => (
    <video data-path={path} data-cache={cache} />
  ),
}));

import SimilarBar from '../renderer/components/detail/similar-bar';

const fetchMock = jest.fn();
let resized: () => void;
const answer = (paths: string[]) =>
  Promise.resolve({
    ok: true,
    json: () =>
      Promise.resolve({ items: paths.map((path) => ({ path, score: 1 })) }),
  });
const filesSent = () =>
  mockSend.mock.calls
    .filter(([type]) => type === 'SIMILAR_FILES')
    .map(([, data]) => data.paths);

beforeEach(() => {
  jest.useFakeTimers();
  mockSend.mockClear();
  fetchMock.mockReset().mockImplementation(() => answer(['c.png', 'a.png']));
  (global as any).fetch = fetchMock;
  (global as any).ResizeObserver = class {
    constructor(callback: () => void) {
      resized = callback;
    }

    observe() {} // eslint-disable-line
    disconnect() {} // eslint-disable-line
  };
  Object.assign(mockContext, {
    settings: { similarBar: 'right', similarThreshold: 98 },
    authToken: 't',
    similarView: null,
    similarSets: indexSimilarSets({
      runAt: 1,
      threshold: 98,
      sets: [['a.png', 'b.png']],
    }),
  });
});
afterEach(() => jest.useRealTimers());
const wait = (ms: number) =>
  act(async () => {
    jest.advanceTimersByTime(ms);
  });

test('the stored set is there at once, the lookup adds to it once the user rests', async () => {
  render(<SimilarBar opened="b.png" />);
  expect(filesSent()).toEqual([['a.png', 'b.png']]);
  expect(fetchMock).not.toHaveBeenCalled();
  await wait(1000);
  expect(fetchMock.mock.calls[0][0]).toBe(
    'http://server/api/similar-sets/near?path=b.png&threshold=98'
  );
  expect(filesSent().pop()).toEqual(['c.png', 'a.png', 'b.png']);
});

test('the lookup tells how censored its files are, the open one too', async () => {
  fetchMock.mockImplementation(() =>
    Promise.resolve({
      ok: true,
      json: () =>
        Promise.resolve({
          censored: 0,
          items: [{ path: 'c.png', censored: 2 }, { path: 'a.png' }],
        }),
    })
  );
  render(<SimilarBar opened="b.png" />);
  await wait(1000);
  const sent = mockSend.mock.calls.filter(([type]) => type === 'SIMILAR_FILES');
  // The stored set first, which says nothing of it.
  expect(sent[0][1].censored).toBeUndefined();
  expect(sent[sent.length - 1][1].censored).toEqual({
    'b.png': 0,
    'c.png': 2,
  });
});

// The list puts a file behind one it looks like, in its set or not, and the
// lookup stops at its nearest hundred: the stored ones have to stay.
test('files stored as look-alikes outside the set are there too, whatever the lookup finds', async () => {
  mockContext.similarSets = indexSimilarSets({
    runAt: 1,
    threshold: 98,
    sets: [['a.png', 'b.png']],
    near: {
      paths: ['b.png', 'x.png'],
      ids: [1, 2],
      ranks: [1, 2],
      lists: [[2], []],
    },
  });
  render(<SimilarBar opened="b.png" />);
  expect(filesSent()).toEqual([['a.png', 'b.png', 'x.png']]);
  await wait(1000);
  expect(filesSent().pop()).toEqual(['c.png', 'a.png', 'b.png', 'x.png']);
});

test('exact copies are left out, unless the setting is off', async () => {
  mockContext.settings = { ...mockContext.settings, similarHide: 'copies' };
  mockContext.similarSets = indexSimilarSets({
    runAt: 1,
    threshold: 98,
    sets: [['a.png', 'b.png', 'd.png', 'd2.png']],
    copies: [[0, 0, 2, 2]],
  });
  fetchMock.mockImplementation(() =>
    Promise.resolve({
      ok: true,
      json: () =>
        Promise.resolve({
          items: [
            { path: 'new.png' },
            { path: 'copy.png', copyOf: 'b.png' },
            { path: 'new2.png', copyOf: 'new.png' },
          ],
        }),
    })
  );
  const { rerender } = render(<SimilarBar opened="b.png" />);
  expect(filesSent()).toEqual([['d.png']]);
  await wait(1000);
  expect(filesSent().pop()).toEqual(['new.png', 'd.png']);
  mockContext.settings = { ...mockContext.settings, similarHide: 'off' };
  rerender(<SimilarBar opened="b.png" />);
  expect(filesSent().pop()).toHaveLength(4);
});

test('files that look the same are left out too when matches are hidden', async () => {
  mockContext.similarSets = indexSimilarSets({
    runAt: 1,
    threshold: 98,
    sets: [['b.png', 'b-small.png', 'd.png', 'd-resaved.jpg']],
    copies: [[0, 1, 2, 3]],
    matches: [[0, 0, 2, 2]],
  });
  fetchMock.mockImplementation(() =>
    Promise.resolve({
      ok: true,
      json: () =>
        Promise.resolve({
          items: [
            { path: 'new.png' },
            { path: 'new-resaved.jpg', matchOf: 'new.png' },
            { path: 'same.png', matchOf: 'b.png' },
            { path: 'copy.png', copyOf: 'new.png', matchOf: 'new.png' },
          ],
        }),
    })
  );
  mockContext.settings = { ...mockContext.settings, similarHide: 'copies' };
  const { rerender } = render(<SimilarBar opened="b.png" />);
  expect(filesSent()).toEqual([['b-small.png', 'd.png', 'd-resaved.jpg']]);
  // The number on the list item counts these, so both go by one rule.
  expect(storedSimilar(mockContext.similarSets, 'b.png', 'copies')).toEqual(
    filesSent()[0]
  );
  await wait(1000);
  expect(filesSent().pop()).toEqual([
    'new.png',
    'new-resaved.jpg',
    'same.png',
    'b-small.png',
    'd.png',
    'd-resaved.jpg',
  ]);
  mockContext.settings = { ...mockContext.settings, similarHide: 'matches' };
  rerender(<SimilarBar opened="b.png" />);
  expect(filesSent().pop()).toEqual(['d.png']);
  expect(storedSimilar(mockContext.similarSets, 'b.png', 'matches')).toEqual([
    'd.png',
  ]);
  await wait(1000);
  expect(filesSent().pop()).toEqual(['new.png', 'd.png']);
});

test('moving on quickly asks nothing for the files passed', async () => {
  const { rerender } = render(<SimilarBar opened="b.png" />);
  await wait(50);
  rerender(<SimilarBar opened="x.png" />);
  await wait(50);
  rerender(<SimilarBar opened="y.png" />);
  await wait(1000);
  expect(fetchMock).toHaveBeenCalledTimes(1);
  expect(fetchMock.mock.calls[0][0]).toMatch(/y\.png/);
});

test('a stored set made with a looser percentage waits for the lookup', () => {
  mockContext.settings.similarThreshold = 99;
  render(<SimilarBar opened="b.png" />);
  expect(filesSent()).toEqual([[]]);
});

test('videos, and a bar switched off, look nothing up', async () => {
  const { rerender } = render(<SimilarBar opened="v.mp4" />);
  await wait(1000);
  mockContext.settings = { similarBar: 'off', similarThreshold: 98 };
  rerender(<SimilarBar opened="b.png" />);
  await wait(1000);
  expect(fetchMock).not.toHaveBeenCalled();
  expect(filesSent().every((p) => p.length === 0)).toBe(true);
});

// The thumbnail made for a GIF is a short MP4, which an <img> can't show.
test('a GIF is previewed by the video player, other files as images', () => {
  mockContext.similarView = {
    opened: 'b.png',
    paths: ['b.png', 'a.GIF'],
    shown: null,
  };
  const { container } = render(<SimilarBar opened="b.png" />);
  const videos = Array.from(container.querySelectorAll('video'));
  expect(videos.map((v) => [v.dataset.path, v.dataset.cache])).toEqual([
    ['a.GIF', 'thumbnail_path_600'],
  ]);
  expect(
    Array.from(container.querySelectorAll('img')).map((i) => i.alt)
  ).toEqual(['b.png']);
});

test('shows the files with the current one marked; a click shows one', () => {
  mockContext.similarView = {
    opened: 'b.png',
    paths: ['b.png', 'a.png'],
    shown: { path: 'a.png' },
  };
  const { container } = render(<SimilarBar opened="b.png" />);
  const thumbs = container.querySelectorAll('button');
  expect(thumbs).toHaveLength(2);
  expect(thumbs[1].getAttribute('aria-current')).toBe('true');
  fireEvent.click(thumbs[0]);
  expect(mockSend).toHaveBeenCalledWith('SIMILAR_SHOW', { path: 'b.png' });
});

test.each([
  ['nothing similar', 'b.png', ['b.png']],
  ['files of another picture', 'x.png', ['b.png', 'a.png']],
])('no bar: %s', (_name, opened, paths) => {
  mockContext.similarView = { opened: 'b.png', paths, shown: null };
  const { container } = render(<SimilarBar opened={opened} />);
  expect(container.querySelectorAll('button')).toHaveLength(0);
});

test('gone with the large image: what is on screen is the selected item again', () => {
  const { unmount } = render(<SimilarBar opened="b.png" />);
  unmount();
  expect(mockSend).toHaveBeenLastCalledWith('SIMILAR_CLOSE');
});

test('with the list over the whole window there is no bar; it returns with the image', () => {
  const { container } = render(<SimilarBar opened="b.png" />);
  const area = container.firstChild as HTMLElement;
  const width = (w: number) => {
    Object.defineProperty(area, 'clientWidth', {
      value: w,
      configurable: true,
    });
    act(() => resized());
  };
  width(0);
  expect(mockSend).toHaveBeenLastCalledWith('SIMILAR_CLOSE');
  mockSend.mockClear();
  width(800);
  expect(filesSent()).toEqual([['a.png', 'b.png']]);
});
