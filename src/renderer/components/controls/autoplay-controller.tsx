import { useSelector } from '@xstate/react';
import { useContext, useEffect, useRef, useState } from 'react';
import { GlobalStateContext } from 'renderer/state';
import { useLoopLengths, useOnScreen } from 'renderer/on-screen';

// A video or animated GIF this many times as long as the set time, or longer,
// goes by the time alone: its loops would hold autoplay for minutes.
export const LOOPS_SKIPPED_AT = 10;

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
 * With both set, a file that loops needs both. A file that reports no loops
 * goes by the time.
 */
export function autoPlayWait(rule: AutoPlayRule, shown: Shown): number | null {
  const time = typeof rule.time === 'number' && rule.time > 0 ? rule.time : 0;
  const loops =
    typeof rule.loops === 'number' && rule.loops > 0 ? rule.loops : 0;
  // A length of 0 is one not known yet, which waits like a short one.
  const waitsForLoops =
    loops > 0 &&
    shown.loopLengths.some(
      (length) => !time || length < time * LOOPS_SKIPPED_AT
    );
  if (waitsForLoops ? shown.loopCount < loops : !time) return null;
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

  useAutoPlay(
    () => libraryService.send('INCREMENT_CURSOR'),
    {
      time: settings.autoPlayTime || false,
      loops: settings.autoPlayVideoLoops || false,
    },
    cursor,
    loopCount
  );

  return null;
}

export function useAutoPlay(
  callback: () => void,
  rule: AutoPlayRule,
  cursor: number,
  loopCount: number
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
  // start with the loops of the one before.
  const since = useRef({ file, moved, at: Date.now(), loops: loopCount });

  const wait = () => {
    const shown = since.current;
    if (shown.file !== file || shown.moved !== moved) {
      since.current = { file, moved, at: Date.now(), loops: loopCount };
    } else if (loopCount < shown.loops) {
      shown.loops = loopCount;
    }
    return autoPlayWait(rule, {
      elapsedMs: Date.now() - since.current.at,
      loopCount: loopCount - since.current.loops,
      loopLengths,
    });
  };
  const latestWait = useRef(wait);
  latestWait.current = wait;

  useEffect(() => {
    const delay = latestWait.current();
    if (delay === null) return undefined;
    // One timer for whichever condition was met last, so a file is left once.
    const timer = setTimeout(() => {
      // Asked again: a timer set for the file before must not move this one,
      // and one that fired a moment early waits out the rest.
      const left = latestWait.current();
      if (left === null) return;
      if (left > 0) {
        setEarly((count) => count + 1);
        return;
      }
      setMoved((count) => count + 1);
      savedCallback.current();
    }, delay);
    return () => clearTimeout(timer);
  }, [file, moved, early, rule.time, rule.loops, loopCount, loopLengths]);
}
