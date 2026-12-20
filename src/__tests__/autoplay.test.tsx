import { act, render } from '@testing-library/react';
import AutoPlayController from '../renderer/components/controls/autoplay-controller';
import {
  gifLoopLength,
  useFileOnScreen,
  useLoopSource,
} from '../renderer/on-screen';

// Autoplay moves to the next file. With both a time and a number of loops set,
// a video or animated GIF needs both; only one at least ten times as long as
// the time goes by the time alone. A file that reports no loops goes by the
// time, or autoplay would stop on it for good.

let mockState: any;
const mockSend = jest.fn();

jest.mock('@xstate/react', () => ({
  useSelector: (_service: any, selector: any) => selector(mockState),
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

type Looping = { length?: number } | null;

// Stands in for the viewer of the file on screen.
function Viewer({ looping }: { looping: Looping }) {
  useLoopSource(!!looping, looping?.length ?? 0);
  return null;
}

// Stands in for the pane that shows the file. Without `file` no pane says
// which file it is, and the cursor's number has to do.
function Pane({ file }: { file: string | null }) {
  useFileOnScreen(file);
  return null;
}

function show(looping: Looping, file: string | null) {
  return (
    <>
      <AutoPlayController />
      <Pane file={file} />
      <Viewer looping={looping} />
    </>
  );
}

function start(
  settings: { autoPlayTime: number | false; autoPlayVideoLoops: number | false },
  looping: Looping,
  file: string | null = null
) {
  mockState = {
    context: { settings, cursor: 0, videoPlayer: { loopCount: 0 } },
  };
  const view = render(show(looping, file));
  let current = looping;
  let shown = file;
  const again = () => view.rerender(show(current, shown));
  return {
    // The cursor's number changes and nothing else: no loop count is set back.
    cursor(cursor: number) {
      mockState.context = { ...mockState.context, cursor };
      again();
    },
    file(next: string) {
      shown = next;
      again();
    },
    loops(count: number) {
      mockState.context.videoPlayer = { loopCount: count };
      again();
    },
    moveTo(cursor: number) {
      mockState.context = {
        ...mockState.context,
        cursor,
        videoPlayer: { loopCount: 0 },
      };
      again();
    },
    viewer(next: Looping) {
      current = next;
      again();
    },
  };
}

const pass = (seconds: number) =>
  act(() => {
    jest.advanceTimersByTime(seconds * 1000);
  });

const moves = () =>
  mockSend.mock.calls.filter(([type]) => type === 'INCREMENT_CURSOR').length;

beforeEach(() => {
  jest.useFakeTimers();
  mockSend.mockClear();
});

afterEach(() => {
  jest.useRealTimers();
});

const both = { autoPlayTime: 5, autoPlayVideoLoops: 2 };

describe('with a time and a number of loops', () => {
  it('waits for the time when a video finished its loops early', () => {
    const item = start(both, { length: 1 });
    pass(2);
    item.loops(2);
    pass(2.9);
    expect(moves()).toBe(0);
    pass(0.2);
    expect(moves()).toBe(1);
  });

  it('waits for the loops when the time is up first', () => {
    const item = start(both, { length: 4 });
    pass(7);
    item.loops(1);
    pass(1);
    expect(moves()).toBe(0);
    item.loops(2);
    pass(0.1);
    expect(moves()).toBe(1);
  });

  it('moves on from a still picture by the time alone', () => {
    start(both, null);
    pass(4.9);
    expect(moves()).toBe(0);
    pass(0.2);
    expect(moves()).toBe(1);
  });

  it('skips the loops of a video ten times as long as the time', () => {
    start(both, { length: 50 });
    pass(5.1);
    expect(moves()).toBe(1);
  });

  it('keeps the loops of a video just under ten times as long', () => {
    const item = start(both, { length: 49 });
    pass(60);
    expect(moves()).toBe(0);
    item.loops(2);
    pass(0.1);
    expect(moves()).toBe(1);
  });

  it('waits for a video whose length is not known yet', () => {
    const item = start(both, {});
    pass(60);
    expect(moves()).toBe(0);
    item.viewer({ length: 50 });
    pass(0.1);
    expect(moves()).toBe(1);
  });

  it('stops waiting for the loops of a video that turned out not to play', () => {
    const item = start(both, {});
    pass(3);
    item.viewer(null);
    pass(1.9);
    expect(moves()).toBe(0);
    pass(0.2);
    expect(moves()).toBe(1);
  });

  it('moves on at once from a video that fails after the time is up', () => {
    const item = start(both, {});
    pass(30);
    item.viewer(null);
    pass(0.1);
    expect(moves()).toBe(1);
  });

  it('counts the time from when the file came on screen', () => {
    const item = start(both, null);
    pass(3);
    item.moveTo(4);
    pass(4.9);
    expect(moves()).toBe(0);
    pass(0.2);
    expect(moves()).toBe(1);
  });

  it('keeps counting when the cursor moves under the same file', () => {
    // A folder that is still loading puts files ahead of the one on screen.
    const item = start(both, null, 'a.png');
    pass(3);
    item.cursor(40);
    pass(1.9);
    expect(moves()).toBe(0);
    pass(0.2);
    expect(moves()).toBe(1);
  });

  it('starts again for a file that took the place at the same cursor', () => {
    // The file on screen was deleted, or the order changed.
    const item = start(both, null, 'a.png');
    pass(3);
    item.file('b.png');
    pass(4.9);
    expect(moves()).toBe(0);
    pass(0.2);
    expect(moves()).toBe(1);
  });

  it('counts only the loops of the file on screen', () => {
    const item = start(both, { length: 1 }, 'a.mp4');
    pass(1);
    item.loops(1);
    item.file('b.mp4');
    pass(6);
    item.loops(2);
    pass(0.1);
    expect(moves()).toBe(0);
    item.loops(3);
    pass(0.1);
    expect(moves()).toBe(1);
  });

  it('follows a loop count that was set back under the same file', () => {
    const item = start(both, { length: 1 }, 'a.mp4');
    item.loops(1);
    item.file('b.mp4');
    pass(6);
    item.loops(0);
    item.loops(2);
    pass(0.1);
    expect(moves()).toBe(1);
  });

  it('moves on once for each file', () => {
    const item = start(both, { length: 1 });
    pass(6);
    item.loops(2);
    item.loops(3);
    item.loops(4);
    pass(0.1);
    expect(moves()).toBe(1);
  });
});

describe('with only one of them', () => {
  it('goes by the time for a video too', () => {
    start({ autoPlayTime: 5, autoPlayVideoLoops: false }, { length: 3 });
    pass(5.1);
    expect(moves()).toBe(1);
  });

  it('goes by the loops of a video, however long it is', () => {
    const item = start(
      { autoPlayTime: false, autoPlayVideoLoops: 2 },
      { length: 500 }
    );
    pass(60);
    item.loops(1);
    pass(0.1);
    expect(moves()).toBe(0);
    item.loops(2);
    pass(0.1);
    expect(moves()).toBe(1);
  });

  it('stays on a still picture when only loops are set', () => {
    start({ autoPlayTime: false, autoPlayVideoLoops: 2 }, null);
    pass(600);
    expect(moves()).toBe(0);
  });

  it('keeps going by the time when the cursor has nowhere else to go', () => {
    start({ autoPlayTime: 5, autoPlayVideoLoops: false }, null);
    pass(5.1);
    expect(moves()).toBe(1);
    pass(4.8);
    expect(moves()).toBe(1);
    pass(0.2);
    expect(moves()).toBe(2);
  });
});

describe('whether a GIF loops', () => {
  it('is not known while its frames are being read', () => {
    expect(gifLoopLength(undefined, false)).toBe(0);
  });

  it('gives the length of one loop in seconds', () => {
    expect(gifLoopLength({ frameCount: 12, duration: 1800 }, true)).toBe(1.8);
  });

  it.each([
    ['one frame', { frameCount: 1, duration: 100 }],
    ['no duration', { frameCount: 12, duration: 0 }],
    ['frames that could not be read', null],
    ['a failed read', undefined],
  ])('does not loop with %s', (_name, metadata) => {
    expect(gifLoopLength(metadata, true)).toBeNull();
  });
});
