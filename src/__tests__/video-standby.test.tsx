import { act, fireEvent, render } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';

// A video autoplay shows next waits in a player of its own, loaded but unseen
// and unheard, and that same player is the one shown when its turn comes: a
// player made at that moment would start with nothing to show. While it waits
// it must not act as the player, and when it is shown it has to do what a
// player does on loading, since its loading is over.

const mockSend = jest.fn();
const mockFindSubtitle = jest.fn<Promise<null>, [string]>(async () => null);
const mockConvert = jest.fn<Promise<{ status: 'failed' }>, [string]>(
  async () => ({ status: 'failed' })
);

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
      libraryService: { send: (...args: any[]) => mockSend(...args) },
    }),
  };
});
jest.mock('../renderer/platform', () => ({
  __esModule: true,
  mediaUrl: (p: string) => `media:${p}`,
  hlsUrl: null,
  playableVideo: {
    lookup: (path: string) => mockConvert(path),
    open: (path: string) => mockConvert(path),
    cancel: () => undefined,
  },
  fetchMediaPreview: async () => null,
  findSubtitle: (path: string) => mockFindSubtitle(path),
}));
jest.mock('../renderer/components/media-viewers/image', () => ({
  __esModule: true,
  Image: () => <div data-testid="fallback" />,
}));
jest.mock('settings', () => ({ clampVolume: (v: number) => v }), {
  virtual: true,
});

import { createRef } from 'react';
import { Video } from '../renderer/components/media-viewers/video';
import { useLoopLengths } from '../renderer/on-screen';

let looping: readonly number[] = [];
function Probe() {
  looping = useLoopLengths();
  return null;
}

let played: HTMLMediaElement[] = [];
beforeAll(() => {
  HTMLMediaElement.prototype.play = jest.fn(function play(
    this: HTMLMediaElement
  ) {
    played.push(this);
    return Promise.resolve();
  });
  HTMLMediaElement.prototype.pause = jest.fn();
});

const shownRef = createRef<HTMLVideoElement>();
const readyRef = createRef<HTMLVideoElement>();
const handleLoad = jest.fn();
const client = new QueryClient({
  defaultOptions: { queries: { retry: false } },
});

// The two places of the detail pane: the file shown, and the video kept ready.
const pane = (shown: string, ready?: string) => (
  <QueryClientProvider client={client}>
    <Probe />
    <div>
      {shown.endsWith('.mp4') ? (
        <Video
          key={shown}
          path={shown}
          orientation="landscape"
          settable
          playSound
          mediaRef={shownRef}
          handleLoad={handleLoad}
        />
      ) : (
        <img alt="" />
      )}
      {ready ? (
        <Video
          key={ready}
          path={ready}
          orientation="landscape"
          settable
          standby
          playSound
          mediaRef={readyRef}
          handleLoad={handleLoad}
        />
      ) : null}
    </div>
  </QueryClientProvider>
);
const settle = () => act(async () => undefined);
const player = (path: string) =>
  document.querySelector(`video[src="media:${path}"]`) as HTMLVideoElement;
const loaded = (video: HTMLVideoElement, width = 1920) => {
  Object.defineProperty(video, 'readyState', { value: 4, configurable: true });
  Object.defineProperty(video, 'videoWidth', { value: width });
  Object.defineProperty(video, 'duration', { value: 12.5 });
};
const sent = (type: string) =>
  mockSend.mock.calls.filter(
    ([event]) => event === type || event?.type === type
  ).length;

beforeEach(() => {
  played = [];
  mockSend.mockClear();
  mockFindSubtitle.mockClear();
  mockConvert.mockClear();
  handleLoad.mockClear();
});

describe('a video kept ready', () => {
  it('is loaded, but not seen, heard or played', async () => {
    render(pane('a.png', 'b.mp4'));
    await settle();
    const ready = player('b.mp4');
    expect(ready.classList.contains('standby')).toBe(true);
    expect(ready.muted).toBe(true);
    expect(ready.autoplay).toBe(false);
    expect(ready.preload).toBe('auto');
    expect(played).toEqual([]);
  });

  it('does nothing a player does', async () => {
    render(pane('a.png', 'b.mp4'));
    await settle();
    const ready = player('b.mp4');
    loaded(ready);
    fireEvent(ready, new Event('durationchange'));
    fireEvent(ready, new Event('loadedmetadata'));
    fireEvent.loadedData(ready);
    fireEvent.timeUpdate(ready);
    await settle();
    // Not the file on screen: its length, its loops and its place are not the
    // ones autoplay and the controls go by, and its subtitles are not shown.
    expect(handleLoad).not.toHaveBeenCalled();
    expect(mockSend).not.toHaveBeenCalled();
    expect(mockFindSubtitle).not.toHaveBeenCalled();
    expect(looping).toEqual([]);
    expect(played).toEqual([]);
  });

  it('shows nothing and converts nothing when it cannot be played', async () => {
    render(pane('a.png', 'b.mp4'));
    await settle();
    fireEvent.error(player('b.mp4'));
    await settle();
    expect(mockConvert).not.toHaveBeenCalled();
    expect(document.querySelector('[data-testid="fallback"]')).toBeNull();
  });
});

describe('when its file is shown', () => {
  it('is the player, the same one, and plays', async () => {
    const view = render(pane('a.png', 'b.mp4'));
    await settle();
    const ready = player('b.mp4');
    loaded(ready);
    view.rerender(pane('b.mp4'));
    await settle();
    expect(player('b.mp4')).toBe(ready);
    expect(document.querySelectorAll('video')).toHaveLength(1);
    expect(ready.classList.contains('standby')).toBe(false);
    expect(ready.muted).toBe(false);
    expect(played).toEqual([ready]);
    expect(shownRef.current).toBe(ready);
    expect(readyRef.current).toBeNull();
  });

  it('takes the place of the video before it', async () => {
    const view = render(pane('a.mp4', 'b.mp4'));
    await settle();
    const before = player('a.mp4');
    const ready = player('b.mp4');
    loaded(ready);
    played = [];
    view.rerender(pane('b.mp4', 'c.mp4'));
    await settle();
    expect(before.isConnected).toBe(false);
    expect(player('b.mp4')).toBe(ready);
    expect(played).toEqual([ready]);
    expect(shownRef.current).toBe(ready);
    expect(readyRef.current).toBe(player('c.mp4'));
  });

  it('does what a player does on loading, once', async () => {
    const view = render(pane('a.png', 'b.mp4'));
    await settle();
    const ready = player('b.mp4');
    loaded(ready);
    fireEvent.loadedData(ready);
    view.rerender(pane('b.mp4'));
    await settle();
    expect(handleLoad).toHaveBeenCalledTimes(1);
    expect(looping).toEqual([12.5]);
    expect(mockFindSubtitle).toHaveBeenCalledWith('b.mp4');
    expect(sent('SET_AVAILABLE_AUDIO_TRACKS')).toBe(1);
    // And from then on it says where it is, and when it has gone round.
    fireEvent.timeUpdate(ready);
    expect(sent('SET_ACTUAL_VIDEO_TIME')).toBe(1);
  });

  it('waits for its load if that has not come yet', async () => {
    const view = render(pane('a.png', 'b.mp4'));
    await settle();
    const ready = player('b.mp4');
    view.rerender(pane('b.mp4'));
    await settle();
    expect(handleLoad).not.toHaveBeenCalled();
    loaded(ready);
    fireEvent.loadedData(ready);
    expect(handleLoad).toHaveBeenCalledTimes(1);
  });

  it('is not moved when it is where it should start', async () => {
    const view = render(pane('a.png', 'b.mp4'));
    await settle();
    const ready = player('b.mp4');
    loaded(ready);
    const moved = jest.fn();
    Object.defineProperty(ready, 'currentTime', { get: () => 0, set: moved });
    view.rerender(pane('b.mp4'));
    await settle();
    // Setting the time of a loaded video is a seek, which holds its start up.
    expect(moved).not.toHaveBeenCalled();
  });

  it('is not sent to a time asked of the video before it', async () => {
    mockState.context.videoPlayer.timeStamp = 7;
    const view = render(pane('a.mp4', 'b.mp4'));
    await settle();
    const ready = player('b.mp4');
    loaded(ready);
    const moved = jest.fn();
    Object.defineProperty(ready, 'currentTime', { get: () => 0, set: moved });
    view.rerender(pane('b.mp4'));
    await settle();
    expect(moved).not.toHaveBeenCalled();
    // A time asked of this one is gone to.
    mockState.context.videoPlayer.timeStamp = 2;
    mockState.context.videoPlayer.eventId = 'f';
    view.rerender(pane('b.mp4'));
    await settle();
    expect(moved).toHaveBeenCalledWith(2);
    mockState.context.videoPlayer.timeStamp = 0;
    mockState.context.videoPlayer.eventId = 'e';
  });

  it('is converted then if it has sound but no picture the browser can show', async () => {
    const view = render(pane('a.png', 'b.mp4'));
    await settle();
    loaded(player('b.mp4'), 0);
    view.rerender(pane('b.mp4'));
    await settle();
    expect(mockConvert).toHaveBeenCalledWith('b.mp4');
  });

  it('is tried again as the player if it could not be played while waiting', async () => {
    const view = render(pane('a.png', 'b.mp4'));
    await settle();
    fireEvent.error(player('b.mp4'));
    await settle();
    view.rerender(pane('b.mp4'));
    await settle();
    // A player again, which gets the tries a player gets.
    fireEvent.error(player('b.mp4'));
    await settle();
    expect(mockConvert).toHaveBeenCalledWith('b.mp4');
  });
});
