import { act, render, renderHook } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';

// Autoplay loads the next file ahead of time. That only saves anything when it
// asks for exactly what the viewer will ask for, so each case here shows the
// file in its real viewer afterwards and compares.

let mockHlsUrl: ((path: string) => string) | null = null;
const mockPreview = jest.fn<Promise<string>, [string, string | false, number?]>(
  async (path, cache) => `thumbs/${cache}/${path}`
);
const mockGifMetadata = jest.fn<Promise<unknown>, [string]>(async () => ({
  frameCount: 4,
  duration: 800,
}));

const mockState = {
  context: {
    videoPlayer: {
      timeStamp: 0,
      loopLength: 0,
      loopStartTime: 0,
      playing: true,
      playbackRate: 1,
      eventId: 'e',
    },
    availableSubtitle: null,
    settings: { subtitlesEnabled: false },
    selectedAudioTrackIndex: 0,
  },
};
jest.mock('@xstate/react', () => ({
  useSelector: (_s: any, selector: any) => selector(mockState),
}));
jest.mock('../renderer/state', () => {
  const React = require('react');
  return {
    __esModule: true,
    GlobalStateContext: React.createContext({
      libraryService: { send: () => undefined },
    }),
  };
});
jest.mock('../renderer/platform', () => ({
  __esModule: true,
  mediaUrl: (p: string, v?: number) => `media:${p}${v ? `?v=${v}` : ''}`,
  get hlsUrl() {
    return mockHlsUrl;
  },
  playableVideo: null,
  fetchMediaPreview: (path: string, cache: string | false, at?: number) =>
    mockPreview(path, cache, at),
  findSubtitle: async () => null,
  getGifMetadata: (path: string) => mockGifMetadata(path),
}));
jest.mock('settings', () => ({ clampVolume: (v: number) => v }), {
  virtual: true,
});

import { createRef } from 'react';
import { Image } from '../renderer/components/media-viewers/image';
import { Video } from '../renderer/components/media-viewers/video';
import { AnimatedGif } from '../renderer/components/media-viewers/animated-gif';
import {
  canStandBy,
  playerKind,
  prefetchFile,
  usePrefetch,
} from '../renderer/prefetch';

// jsdom loads no pictures: what is asked for is all there is to see.
let pictures: { src: string; decoded: boolean }[] = [];
let players: HTMLVideoElement[] = [];
const stopped = jest.fn();

beforeAll(() => {
  HTMLMediaElement.prototype.play = jest.fn(async () => undefined);
  HTMLMediaElement.prototype.pause = jest.fn();
  HTMLMediaElement.prototype.load = function load() {
    stopped(this);
  };
  (window as any).Image = class {
    src = '';

    decoded = false;

    constructor() {
      pictures.push(this);
    }

    decode() {
      this.decoded = true;
      return Promise.resolve();
    }
  };
  const create = document.createElement.bind(document);
  jest.spyOn(document, 'createElement').mockImplementation(((
    tag: string,
    options?: ElementCreationOptions
  ) => {
    const made = create(tag, options);
    if (tag === 'video') players.push(made as HTMLVideoElement);
    return made;
  }) as typeof document.createElement);
});

let client: QueryClient;
beforeEach(() => {
  pictures = [];
  players = [];
  stopped.mockClear();
  mockPreview.mockClear();
  mockGifMetadata.mockClear();
  mockHlsUrl = null;
  // What was fetched ahead must be found, not fetched again.
  client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity } },
  });
});

const settle = () => act(async () => undefined);
const shown = async (viewer: JSX.Element, tag: 'img' | 'video') => {
  const view = render(
    <QueryClientProvider client={client}>{viewer}</QueryClientProvider>
  );
  await settle();
  return view.container.querySelector(tag)?.getAttribute('src');
};
const picture = (path: string, cache: any = false, version = 0) => (
  <Image path={path} orientation="unknown" cache={cache} version={version} />
);

describe('a picture', () => {
  it('is asked for and decoded as its viewer will ask for it', async () => {
    prefetchFile(
      { path: 'a.png' },
      { cache: false, version: 0, useHLS: false },
      client
    );
    await settle();
    expect(pictures).toEqual([{ src: 'media:a.png', decoded: true }]);
    // No thumbnail is looked up for a file that is shown as it is.
    expect(mockPreview).not.toHaveBeenCalled();
    expect(await shown(picture('a.png'), 'img')).toBe(pictures[0].src);
  });

  it('is asked for in the version the pane shows', async () => {
    prefetchFile(
      { path: 'a.png' },
      { cache: false, version: 3, useHLS: false },
      client
    );
    await settle();
    expect(pictures.map((p) => p.src)).toEqual(['media:a.png?v=3']);
    expect(await shown(picture('a.png', false, 3), 'img')).toBe(
      pictures[0].src
    );
  });

  it('is the thumbnail when the pane shows thumbnails, looked up once', async () => {
    const cache = 'thumbnail_path_1200';
    prefetchFile(
      { path: 'a.png' },
      { cache, version: 0, useHLS: false },
      client
    );
    await settle();
    expect(pictures.map((p) => p.src)).toEqual([
      'media:thumbs/thumbnail_path_1200/a.png',
    ]);
    expect(await shown(picture('a.png', cache), 'img')).toBe(pictures[0].src);
    expect(mockPreview).toHaveBeenCalledTimes(1);
  });

  it('is not asked for once it is no longer wanted', async () => {
    const release = prefetchFile(
      { path: 'a.png' },
      { cache: 'thumbnail_path_600', version: 0, useHLS: false },
      client
    );
    // Before the thumbnail's place is known.
    release();
    await settle();
    expect(pictures).toEqual([]);
  });
});

describe('a GIF', () => {
  it('has its frames read ahead too, so its loops are known at once', async () => {
    prefetchFile(
      { path: 'a.gif' },
      { cache: false, version: 0, useHLS: false },
      client
    );
    await settle();
    expect(pictures.map((p) => p.src)).toEqual(['media:a.gif']);
    const src = await shown(
      <AnimatedGif path="a.gif" orientation="unknown" />,
      'img'
    );
    expect(src).toBe(pictures[0].src);
    expect(mockGifMetadata).toHaveBeenCalledTimes(1);
  });

  it('is a video where the pane shows thumbnails, as the pane has it', () => {
    expect(playerKind('a.gif', false)).toBe('gif');
    expect(playerKind('a.gif', 'thumbnail_path_600')).toBe('video');
  });
});

describe('a video', () => {
  const options = { cache: false as const, version: 0, useHLS: false };

  it('starts loading in a player nobody sees or hears', async () => {
    prefetchFile({ path: 'a.mp4' }, options, client);
    await settle();
    const [ahead] = players;
    expect(ahead.getAttribute('src')).toBe('media:a.mp4');
    expect(ahead.muted).toBe(true);
    expect(ahead.preload).toBe('auto');
    expect(ahead.autoplay).toBe(false);
    expect(ahead.isConnected).toBe(false);
    const src = await shown(
      <Video
        path="a.mp4"
        orientation="landscape"
        settable
        mediaRef={createRef<HTMLVideoElement>()}
      />,
      'video'
    );
    expect(src).toBe(ahead.getAttribute('src'));
  });

  it('stops loading when it is no longer wanted', () => {
    const release = prefetchFile({ path: 'a.mp4' }, options, client);
    release();
    expect(players[0].hasAttribute('src')).toBe(false);
    expect(stopped).toHaveBeenCalledWith(players[0]);
  });

  it('is its thumbnail where the pane shows thumbnails, taken at its time', async () => {
    const cache = 'thumbnail_path_600' as const;
    prefetchFile(
      { path: 'a.mp4', timeStamp: 7 },
      { ...options, cache },
      client
    );
    await settle();
    expect(mockPreview).toHaveBeenCalledWith('a.mp4', cache, 7);
    const [ahead] = players;
    expect(ahead.getAttribute('src')).toBe(
      'media:thumbs/thumbnail_path_600/a.mp4'
    );
    const src = await shown(
      <Video
        path="a.mp4"
        orientation="landscape"
        cache={cache}
        startTime={7}
        mediaRef={createRef<HTMLVideoElement>()}
      />,
      'video'
    );
    expect(src).toBe(ahead.getAttribute('src'));
    expect(mockPreview).toHaveBeenCalledTimes(1);
  });

  it('is left alone where it will be streamed', () => {
    mockHlsUrl = (path) => `hls:${path}`;
    prefetchFile({ path: 'a.mp4' }, { ...options, useHLS: true }, client);
    expect(players).toEqual([]);
    // Streaming is a setting: without it the file itself is played.
    prefetchFile({ path: 'a.mp4' }, options, client);
    expect(players).toHaveLength(1);
  });
});

// The detail pane keeps such a video ready in a player of its own instead.
it('a video can wait in a player where the file itself is played', () => {
  const options = { cache: false as const, version: 0, useHLS: false };
  expect(canStandBy('a.mp4', options)).toBe(true);
  expect(canStandBy('a.png', options)).toBe(false);
  expect(canStandBy('a.gif', options)).toBe(false);
  expect(canStandBy('a.mp3', options)).toBe(false);
  expect(canStandBy('a.mp4', { ...options, cache: 'thumbnail_path_600' })).toBe(
    false
  );
  expect(canStandBy('a.mp4', { ...options, useHLS: true })).toBe(true);
  mockHlsUrl = (path) => `hls:${path}`;
  expect(canStandBy('a.mp4', { ...options, useHLS: true })).toBe(false);
});

it('a sound file is not loaded ahead', async () => {
  prefetchFile(
    { path: 'a.mp3' },
    { cache: false, version: 0, useHLS: false },
    client
  );
  await settle();
  expect(pictures).toEqual([]);
  expect(players).toEqual([]);
});

describe('the files wanted next', () => {
  const options = { cache: false as const, version: 0, useHLS: false };
  const wrapper = ({ children }: { children: React.ReactNode }) => (
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  );

  it('are each asked for once, and let go when another takes their place', () => {
    const view = renderHook(
      ({ paths }) =>
        usePrefetch(
          paths.map((path) => ({ path })),
          options
        ),
      {
        wrapper,
        initialProps: { paths: ['b.mp4', 'z.mp4'] as string[] },
      }
    );
    expect(players.map((p) => p.getAttribute('src'))).toEqual([
      'media:b.mp4',
      'media:z.mp4',
    ]);
    // The group moves on; the next item is still the same one.
    view.rerender({ paths: ['c.mp4', 'z.mp4'] });
    expect(players.map((p) => p.getAttribute('src'))).toEqual([
      null,
      'media:z.mp4',
      'media:c.mp4',
    ]);
    view.unmount();
    expect(players.map((p) => p.getAttribute('src'))).toEqual([
      null,
      null,
      null,
    ]);
  });

  it('are asked for again when the pane shows them another way', () => {
    const view = renderHook(
      ({ version }) =>
        usePrefetch([{ path: 'b.mp4' }], { ...options, version }),
      {
        wrapper,
        initialProps: { version: 0 },
      }
    );
    view.rerender({ version: 1 });
    expect(players.map((p) => p.getAttribute('src'))).toEqual([
      null,
      'media:b.mp4?v=1',
    ]);
  });
});
