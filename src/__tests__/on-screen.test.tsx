import { act, fireEvent, render, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';

// Autoplay waits for the loops of a file only while its viewer says it loops.
// Each way a viewer ends up with nothing that loops has to take that back, or
// autoplay stays on the file for good.

let mockGifMetadata: () => Promise<unknown> = async () => null;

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
  hlsUrl: null,
  playableVideo: null,
  fetchMediaPreview: async () => null,
  findSubtitle: async () => null,
  getGifMetadata: () => mockGifMetadata(),
}));
jest.mock('../renderer/components/media-viewers/image', () => ({
  __esModule: true,
  Image: () => <div data-testid="fallback" />,
}));
jest.mock('../renderer/components/media-viewers/media-error', () => ({
  __esModule: true,
  default: () => <div data-testid="unavailable" />,
}));
jest.mock('settings', () => ({ clampVolume: (v: number) => v }), { virtual: true });

import { createRef } from 'react';
import { Video } from '../renderer/components/media-viewers/video';
import { AnimatedGif } from '../renderer/components/media-viewers/animated-gif';
import { useLoopLengths } from '../renderer/on-screen';

let looping: readonly number[] = [];
function Probe() {
  looping = useLoopLengths();
  return null;
}

const show = (viewer: JSX.Element) => {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  const ui = (shown: JSX.Element | null) => (
    <QueryClientProvider client={client}>
      <Probe />
      {shown}
    </QueryClientProvider>
  );
  const view = render(ui(viewer));
  return { leave: () => view.rerender(ui(null)) };
};
const settle = () => act(async () => undefined);
const loops = (lengths: number[]) =>
  waitFor(() => expect(looping).toEqual(lengths));

beforeAll(() => {
  HTMLMediaElement.prototype.play = jest.fn(async () => undefined);
  HTMLMediaElement.prototype.pause = jest.fn();
});

describe('the large video', () => {
  const video = (settable = true) => (
    <Video
      path="a.mp4"
      orientation="landscape"
      settable={settable}
      mediaRef={createRef<HTMLVideoElement>()}
    />
  );
  const player = () => document.querySelector('video') as HTMLVideoElement;

  it('loops, with a length not known until the file says it', async () => {
    show(video());
    await settle();
    expect(looping).toEqual([0]);
    Object.defineProperty(player(), 'duration', { value: 12.5 });
    fireEvent(player(), new Event('durationchange'));
    expect(looping).toEqual([12.5]);
  });

  it('does not once it could not be played and a picture stands in', async () => {
    show(video());
    await settle();
    fireEvent.error(player());
    await settle();
    expect(document.querySelector('[data-testid="fallback"]')).toBeTruthy();
    expect(looping).toEqual([]);
  });

  it('does not when it is a thumbnail in a list', async () => {
    show(video(false));
    await settle();
    expect(looping).toEqual([]);
  });

  it('does not after it left the screen', async () => {
    const view = show(video());
    await settle();
    expect(looping).toEqual([0]);
    view.leave();
    expect(looping).toEqual([]);
  });
});

describe('the animated GIF', () => {
  const gif = (
    <AnimatedGif path="a.gif" orientation="landscape" scaleMode="cover" />
  );

  it('loops, with a length not known while its frames are read', async () => {
    let read: (metadata: unknown) => void = () => undefined;
    mockGifMetadata = () => new Promise((resolve) => (read = resolve));
    show(gif);
    await settle();
    expect(looping).toEqual([0]);
    act(() => read({ frameCount: 12, duration: 1800 }));
    await loops([1.8]);
  });

  it.each([
    ['has one frame', async () => ({ frameCount: 1, duration: 0 })],
    ['has frames nobody could read', async () => null],
    [
      'has frames whose read failed',
      async () => {
        throw new Error('no such file');
      },
    ],
  ])('does not when it %s', async (_name, metadata) => {
    mockGifMetadata = metadata;
    show(gif);
    expect(looping).toEqual([0]);
    await loops([]);
  });

  it('does not once it failed to load', async () => {
    mockGifMetadata = async () => ({ frameCount: 12, duration: 1800 });
    show(gif);
    await loops([1.8]);
    fireEvent.error(document.querySelector('img') as HTMLImageElement);
    expect(document.querySelector('[data-testid="unavailable"]')).toBeTruthy();
    expect(looping).toEqual([]);
  });
});
