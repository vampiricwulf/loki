import { act, render } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';

// In the web viewer a video can play as a stream the server makes. Autoplay
// waits for its loops like for those of any other video, so it has to start
// over at its end, and one that is not made yet must not be waited for.

const mockState = {
  context: {
    videoPlayer: { timeStamp: 0, loopLength: 0, loopStartTime: 0, playing: true, playbackRate: 1, eventId: 'e' },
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
    GlobalStateContext: React.createContext({ libraryService: { send: () => undefined } }),
  };
});
jest.mock('../renderer/platform', () => ({
  __esModule: true,
  mediaUrl: (p: string) => `media:${p}`,
  hlsUrl: (p: string) => `stream:${p}?`,
  playableVideo: null,
  fetchMediaPreview: async () => null,
  findSubtitle: async () => null,
}));
jest.mock('../renderer/components/media-viewers/image', () => ({
  __esModule: true,
  Image: () => <div data-testid="fallback" />,
}));
jest.mock('settings', () => ({ clampVolume: (v: number) => v }), { virtual: true });
// The player that feeds a stream to the browser: not what is tested here.
jest.mock('hls.js', () => {
  const Hls: any = jest.fn(() => ({
    loadSource: () => undefined,
    attachMedia: () => undefined,
    on: () => undefined,
    destroy: () => undefined,
  }));
  Hls.isSupported = () => true;
  Hls.Events = {};
  return { __esModule: true, default: Hls };
});

import { createRef } from 'react';
import { Video } from '../renderer/components/media-viewers/video';
import { useLoopLengths } from '../renderer/on-screen';

let looping: readonly number[] = [];
function Probe() {
  looping = useLoopLengths();
  return null;
}

const show = async (status: 'ready' | 'none') => {
  global.fetch = jest.fn(async () => ({
    ok: true,
    json: async () => ({ status, url: 'stream.m3u8' }),
  })) as unknown as typeof fetch;
  render(
    <QueryClientProvider client={new QueryClient()}>
      <Probe />
      <Video
        path="a.mp4"
        orientation="landscape"
        settable
        useHLS
        mediaRef={createRef<HTMLVideoElement>()}
      />
    </QueryClientProvider>
  );
  for (let i = 0; i < 5; i += 1) await act(async () => undefined);
};

beforeAll(() => {
  HTMLMediaElement.prototype.play = jest.fn(async () => undefined);
  HTMLMediaElement.prototype.pause = jest.fn();
});

it('starts over at its end, so its loops are counted', async () => {
  await show('ready');
  expect(document.querySelector('video')?.loop).toBe(true);
  expect(looping).toEqual([0]);
});

it('is not waited for while it is not made yet', async () => {
  await show('none');
  expect(document.querySelector('video')).toBeNull();
  expect(looping).toEqual([]);
});
