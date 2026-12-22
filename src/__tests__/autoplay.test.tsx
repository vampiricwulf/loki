import { act, render } from '@testing-library/react';
import AutoPlayController from '../renderer/components/controls/autoplay-controller';
import { setDetailPeek } from '../renderer/detail-peek';
import {
  gifLoopLength,
  useFileOnScreen,
  useLoopSource,
} from '../renderer/on-screen';

// Autoplay moves to the next file. With both a time and a number of loops set,
// a video or animated GIF needs both; one at least ten times as long as the
// time is played through once instead of all its loops. A file that reports no
// loops goes by the time, or autoplay would stop on it for good.
//
// A picture with look-alikes folded behind it plays them like frames, one a
// second, and a pass through them all is a loop.

let mockState: any;
// Stands in for the library's state: the side bar's file that is shown.
const mockSend = jest.fn((type: string, payload?: any) => {
  const group = mockState.context.group;
  if (type !== 'SIMILAR_SHOW' || !group) return;
  mockState.context = {
    ...mockState.context,
    group: { ...group, at: group.paths.indexOf(payload.path) },
  };
});

jest.mock('@xstate/react', () => ({
  useSelector: (_service: any, selector: any) => selector(mockState),
}));

jest.mock('../renderer/state', () => {
  const React = require('react');
  return {
    __esModule: true,
    GlobalStateContext: React.createContext({
      libraryService: {
        send: (type: string, payload?: any) => mockSend(type, payload),
        getSnapshot: () => mockState,
      },
    }),
  };
});

// Which files the side bar holds is the library's business, tested in
// autoplay-group.test.ts.
jest.mock('../renderer/autoplay-group', () => ({
  __esModule: true,
  autoPlayGroup: (context: any) => context.group ?? null,
}));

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
  settings: {
    autoPlayTime: number | false;
    autoPlayVideoLoops: number | false;
  },
  looping: Looping,
  file: string | null = null,
  group: string[] | null = null
) {
  mockState = {
    context: {
      settings,
      cursor: 0,
      videoPlayer: { loopCount: 0 },
      group: group && { paths: group, at: 0 },
    },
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
    // The side bar's files change, or the user moves in them.
    group(paths: string[] | null, at = mockState.context.group?.at ?? 0) {
      mockState.context = {
        ...mockState.context,
        group: paths && { paths, at },
      };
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

// In steps, as a screen is drawn between one timer and the next.
const pass = (seconds: number) => {
  for (let left = Math.round(seconds * 1000); left > 0; left -= 100) {
    act(() => {
      jest.advanceTimersByTime(Math.min(100, left));
    });
  }
};

const moves = () =>
  mockSend.mock.calls.filter(([type]) => type === 'INCREMENT_CURSOR').length;

// What autoplay did, in order: the files it showed and `next` for a move.
const did = () =>
  mockSend.mock.calls.map(([type, payload]) =>
    type === 'SIMILAR_SHOW' ? payload.path : 'next'
  );

beforeEach(() => {
  jest.useFakeTimers();
  mockSend.mockClear();
});

afterEach(() => {
  jest.useRealTimers();
  setDetailPeek(null);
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

  it('plays a video ten times as long as the time to its end, once', () => {
    const item = start(both, { length: 50 });
    pass(49.9);
    expect(moves()).toBe(0);
    item.loops(1);
    pass(0.1);
    expect(moves()).toBe(1);
  });

  it('keeps the loops of a video just under ten times as long', () => {
    const item = start(both, { length: 49 });
    pass(60);
    item.loops(1);
    pass(0.1);
    expect(moves()).toBe(0);
    item.loops(2);
    pass(0.1);
    expect(moves()).toBe(1);
  });

  it('waits for a video whose length is not known yet', () => {
    const item = start(both, {});
    pass(60);
    item.loops(1);
    pass(0.1);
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

describe('a picture with look-alikes behind it', () => {
  const abc = ['a', 'b', 'c'];
  const many = (count: number) =>
    Array.from({ length: count }, (_, i) => `p${i}`);

  it('shows each for a second and takes a pass through them as a loop', () => {
    start({ autoPlayTime: 4, autoPlayVideoLoops: 2 }, null, 'a', abc);
    pass(0.9);
    expect(did()).toEqual([]);
    pass(0.2);
    expect(did()).toEqual(['b']);
    pass(1);
    expect(did()).toEqual(['b', 'c']);
    pass(1);
    expect(did()).toEqual(['b', 'c', 'a']);
    pass(2.8);
    expect(did()).toEqual(['b', 'c', 'a', 'b', 'c']);
    // The second pass ends: back to the listed file, and on.
    pass(0.2);
    expect(did()).toEqual(['b', 'c', 'a', 'b', 'c', 'a', 'next']);
  });

  it('keeps showing them until the time is up when the passes are done early', () => {
    start({ autoPlayTime: 10, autoPlayVideoLoops: 2 }, null, 'a', abc);
    pass(9.9);
    expect(moves()).toBe(0);
    expect(did()).toEqual(['b', 'c', 'a', 'b', 'c', 'a', 'b', 'c', 'a']);
    pass(0.2);
    expect(did().slice(-1)).toEqual(['next']);
    expect(moves()).toBe(1);
  });

  it('goes through them once when there are ten times as many as its seconds', () => {
    start({ autoPlayTime: 2, autoPlayVideoLoops: 2 }, null, 'p0', many(20));
    pass(19.9);
    expect(did()).toEqual(many(20).slice(1));
    pass(0.2);
    expect(did().slice(-2)).toEqual(['p0', 'next']);
  });

  it('keeps the passes when there are just under ten times as many', () => {
    start({ autoPlayTime: 2, autoPlayVideoLoops: 2 }, null, 'p0', many(19));
    pass(37.9);
    expect(moves()).toBe(0);
    pass(0.2);
    expect(moves()).toBe(1);
  });

  it('leaves a still picture after its passes when only loops are set', () => {
    start({ autoPlayTime: false, autoPlayVideoLoops: 1 }, null, 'a', abc);
    pass(2.9);
    expect(moves()).toBe(0);
    pass(0.2);
    expect(did()).toEqual(['b', 'c', 'a', 'next']);
  });

  it('shows them for as long as the time when only the time is set', () => {
    start({ autoPlayTime: 3, autoPlayVideoLoops: false }, null, 'p0', many(5));
    pass(2.9);
    expect(did()).toEqual(['p1', 'p2']);
    pass(0.2);
    expect(did()).toEqual(['p1', 'p2', 'p0', 'next']);
  });

  it('takes no loop from a GIF among them', () => {
    const item = start(
      { autoPlayTime: 4, autoPlayVideoLoops: 2 },
      { length: 0.5 },
      'a',
      abc
    );
    pass(0.5);
    item.loops(5);
    pass(5.4);
    expect(moves()).toBe(0);
    pass(0.2);
    expect(moves()).toBe(1);
  });

  it('goes to the end of a group that grew during the pass', () => {
    const item = start(
      { autoPlayTime: false, autoPlayVideoLoops: 1 },
      null,
      'a',
      abc
    );
    pass(1.5);
    item.group([...abc, 'd', 'e']);
    pass(3.4);
    expect(did()).toEqual(['b', 'c', 'd', 'e']);
    pass(0.2);
    expect(did()).toEqual(['b', 'c', 'd', 'e', 'a', 'next']);
  });

  it('gives the listed file a full second when the others are found late', () => {
    const item = start(
      { autoPlayTime: false, autoPlayVideoLoops: 1 },
      null,
      'a'
    );
    pass(2.5);
    item.group(abc);
    pass(0.9);
    expect(did()).toEqual([]);
    pass(0.2);
    expect(did()).toEqual(['b']);
  });

  it("starts a file's second when it is asked for, not when it is drawn", () => {
    start({ autoPlayTime: false, autoPlayVideoLoops: 2 }, null, 'a', abc);
    // The screen is drawn 80 ms after the first step was due.
    act(() => {
      jest.advanceTimersByTime(1080);
    });
    expect(did()).toEqual(['b']);
    pass(0.97);
    expect(did()).toEqual(['b', 'c']);
  });

  it('waits out the rest when its timer fires a moment early', () => {
    start({ autoPlayTime: false, autoPlayVideoLoops: 2 }, null, 'a', abc);
    pass(0.5);
    // The clock reads 50 ms less than the timer counted.
    jest.setSystemTime(Date.now() - 50);
    pass(0.5);
    expect(did()).toEqual([]);
    pass(0.1);
    expect(did()).toEqual(['b']);
  });

  it('gives a file the user moved to a full second', () => {
    const item = start(
      { autoPlayTime: false, autoPlayVideoLoops: 1 },
      null,
      'a',
      many(5)
    );
    pass(0.5);
    item.group(many(5), 2);
    pass(0.9);
    expect(did()).toEqual([]);
    pass(0.2);
    expect(did()).toEqual(['p3']);
  });

  it('starts with the listed file again when the list has no other', () => {
    start({ autoPlayTime: false, autoPlayVideoLoops: 1 }, null, 'a', [
      'a',
      'b',
    ]);
    pass(2.1);
    expect(did()).toEqual(['b', 'a', 'next']);
    // The same file stays: a whole pass again, not the rest of the last.
    pass(1.8);
    expect(moves()).toBe(1);
    pass(0.2);
    expect(did()).toEqual(['b', 'a', 'next', 'b', 'a', 'next']);
  });

  it('leaves them alone while another file covers the picture', () => {
    setDetailPeek('other');
    start({ autoPlayTime: 4, autoPlayVideoLoops: 2 }, null, 'other', abc);
    pass(3.9);
    expect(did()).toEqual([]);
    pass(0.2);
    expect(did()).toEqual(['next']);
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
