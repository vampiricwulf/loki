import { useSelector } from '@xstate/react';
import { useContext, useEffect, useMemo, useRef, useState } from 'react';
import { GlobalStateContext } from 'renderer/state';
import { useLoopLengths, useOnScreen } from 'renderer/on-screen';
import { autoPlayGroup } from 'renderer/autoplay-group';
import { useDetailPeek } from 'renderer/detail-peek';

// A video or animated GIF this many times as long as the set time, or longer,
// is played through once: all its loops would hold autoplay for minutes, and
// the time alone would cut it off near its start.
export const LOOPS_SKIPPED_AT = 10;

// A picture's look-alikes are played like the frames of a file that loops:
// each stays this many seconds, and a pass through them all is one loop.
export const GROUP_FRAME_SECONDS = 1;

type Group = {
  /** How many files it has, the listed one included. */
  size: number;
  /** Which of them is on screen. */
  at: number;
  /** Puts another of them on screen. */
  show: (at: number) => void;
};

type AutoPlayRule = {
  /** Seconds each file stays at least, or false. */
  time: number | false;
  /** Loops a video or animated GIF plays at least, or false. */
  loops: number | false;
};

type Shown = {
  /** Milliseconds since the file came on screen. */
  elapsedMs: number;
  /** Loops it has played since. */
  loopCount: number;
  /** See useLoopLengths: empty when nothing on screen loops. */
  loopLengths: readonly number[];
};

/**
 * How long autoplay still has to wait before it moves on, in milliseconds, or
 * null while it waits for something other than the clock: more loops, or a
 * still picture with only loops set.
 *
 * With both set, a file that loops needs both, or one loop when it is long
 * (LOOPS_SKIPPED_AT). A file that reports no loops goes by the time.
 */
export function autoPlayWait(rule: AutoPlayRule, shown: Shown): number | null {
  const time = typeof rule.time === 'number' && rule.time > 0 ? rule.time : 0;
  const loops =
    typeof rule.loops === 'number' && rule.loops > 0 ? rule.loops : 0;
  const waitsForLoops = loops > 0 && shown.loopLengths.length > 0;
  // A length of 0 is one not known yet, which waits like a short one.
  const repeats = shown.loopLengths.some(
    (length) => !time || length < time * LOOPS_SKIPPED_AT
  );
  const needed = repeats ? loops : 1;
  if (waitsForLoops ? shown.loopCount < needed : !time) return null;
  return Math.max(0, time * 1000 - shown.elapsedMs);
}

export default function AutoPlayController() {
  const { libraryService } = useContext(GlobalStateContext);
  const settings = useSelector(
    libraryService,
    (state) => state.context.settings
  );
  const loopCount = useSelector(
    libraryService,
    (state) => state.context.videoPlayer.loopCount
  );
  const cursor = useSelector(libraryService, (state) => state.context.cursor);
  // A peek covers the picture with another file: nothing to play behind it.
  const peek = useDetailPeek();
  const size = useSelector(libraryService, (state) =>
    peek ? 0 : autoPlayGroup(state.context)?.paths.length ?? 0
  );
  const at = useSelector(
    libraryService,
    (state) => autoPlayGroup(state.context)?.at ?? 0
  );
  const group = useMemo(
    () =>
      size > 0
        ? {
            size,
            at,
            show: (next: number) => {
              // Asked now: the bar's files may have changed since this render.
              const path = autoPlayGroup(libraryService.getSnapshot().context)
                ?.paths[next];
              if (path) libraryService.send('SIMILAR_SHOW', { path });
            },
          }
        : null,
    [size, at, libraryService]
  );

  useAutoPlay(
    () => libraryService.send('INCREMENT_CURSOR'),
    {
      time: settings.autoPlayTime || false,
      loops: settings.autoPlayVideoLoops || false,
    },
    cursor,
    loopCount,
    group
  );

  return null;
}

export function useAutoPlay(
  callback: () => void,
  rule: AutoPlayRule,
  cursor: number,
  loopCount: number,
  group: Group | null = null
) {
  const savedCallback = useRef(callback);
  useEffect(() => {
    savedCallback.current = callback;
  }, [callback]);

  const loopLengths = useLoopLengths();
  // The file, where a pane says which it is. The cursor's number alone moves
  // under the same file while a folder loads, and stays when a file is deleted.
  const file = useOnScreen() ?? `cursor ${cursor}`;
  // Counts the moves made here, so the clock starts again after one that left
  // the same file on screen (a list of one file).
  const [moved, setMoved] = useState(0);
  const [early, setEarly] = useState(0);
  // `loops` is the count when the file came on screen: the count is only set
  // back when the cursor moves, so a file that took another's place would
  // start with the loops of the one before. `passes` are those made through
  // its group.
  const since = useRef({
    file,
    moved,
    at: Date.now(),
    loops: loopCount,
    passes: 0,
  });
  // The file of the group on screen and since when; none without a group, so
  // the listed file has its whole second when the others are found late.
  const frame = useRef({ of: '', at: 0 });

  // While a group plays, its passes are the loops and its files the length.
  // A GIF among them is on screen for a second and reports loops of its own.
  const wait = (passed = 0) => {
    const shown = since.current;
    if (shown.file !== file || shown.moved !== moved) {
      since.current = {
        file,
        moved,
        at: Date.now(),
        loops: loopCount,
        passes: 0,
      };
    } else if (loopCount < shown.loops) {
      shown.loops = loopCount;
    }
    since.current.passes += passed;
    return autoPlayWait(rule, {
      elapsedMs: Date.now() - since.current.at,
      loopCount: group ? since.current.passes : loopCount - since.current.loops,
      loopLengths: group ? [group.size * GROUP_FRAME_SECONDS] : loopLengths,
    });
  };

  const frameOf = (move: number, at: number) => `${file}\n${move}\n${at}`;
  // Its second starts when autoplay asks for a file, not when it is drawn.
  // Should the bar not follow, the file that stayed gets another second.
  const showFrame = (move: number, at: number) => {
    frame.current = { of: frameOf(move, at), at: Date.now() };
    if (group && at !== group.at) group.show(at);
  };

  /** Milliseconds until the group's next file is due; null without a group. */
  const frameLeft = () => {
    const of = group ? frameOf(moved, group.at) : '';
    if (frame.current.of !== of) frame.current = { of, at: Date.now() };
    return group
      ? Math.max(
          0,
          GROUP_FRAME_SECONDS * 1000 - (Date.now() - frame.current.at)
        )
      : null;
  };

  const leave = () => {
    // A list of one file keeps the same item: its group starts again.
    if (group) showFrame(moved + 1, 0);
    setMoved((count) => count + 1);
    savedCallback.current();
  };

  // One timer for whatever is due first, so a file is left once and the
  // group's first file is not shown again in the moment autoplay moves on.
  const due = () => {
    const next = frameLeft();
    if (group && next === 0) {
      const last = group.at >= group.size - 1;
      if (wait(last ? 1 : 0) === 0) {
        leave();
        return;
      }
      showFrame(moved, last ? 0 : group.at + 1);
      setEarly((count) => count + 1);
      return;
    }
    // Asked again: a timer set for the file before must not move this one,
    // and one that fired a moment early waits out the rest.
    const left = wait();
    if (left === 0) leave();
    else if (left !== null || next !== null) setEarly((count) => count + 1);
  };

  const latest = useRef({ wait, frameLeft, due });
  latest.current = { wait, frameLeft, due };

  useEffect(() => {
    const left = latest.current.wait();
    const next = latest.current.frameLeft();
    if (left === null && next === null) return undefined;
    const timer = setTimeout(
      () => latest.current.due(),
      Math.min(left ?? Infinity, next ?? Infinity)
    );
    return () => clearTimeout(timer);
  }, [
    file,
    moved,
    early,
    rule.time,
    rule.loops,
    loopCount,
    loopLengths,
    group?.size,
    group?.at,
  ]);
}
