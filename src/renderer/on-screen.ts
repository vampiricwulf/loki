import { useEffect, useSyncExternalStore } from 'react';

// What the viewers say about the file on screen, for autoplay. It is kept here
// rather than in the library's state because only a mounted viewer knows it.
//
// Which file it is: the cursor's number is not enough, since it moves under the
// same file while a folder is still loading, and stays when a file is deleted
// or the order changes.
//
// Whether it plays in loops and says when one ends (VIDEO_LOOPED): the large
// video and the animated GIF do. Autoplay waits for loops only while one of
// them is there. A still picture, a sound file, a GIF of one frame and a video
// that could not be played report no loops, so waiting for theirs would stop
// autoplay for good. Two panes can each show such a file.

const sources = new Map<symbol, number>();
const listeners = new Set<() => void>();
let lengths: readonly number[] = [];
let onScreen: string | null = null;

function notify() {
  listeners.forEach((listener) => listener());
}

function changed() {
  lengths = Array.from(sources.values());
  notify();
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

/** Says which file the main pane shows; null for none. */
export function useFileOnScreen(file: string | null) {
  useEffect(() => {
    if (file === null) return undefined;
    onScreen = file;
    notify();
    return () => {
      if (onScreen !== file) return;
      onScreen = null;
      notify();
    };
  }, [file]);
}

/** The file the main pane shows, or null when no pane says. */
export function useOnScreen(): string | null {
  return useSyncExternalStore(subscribe, () => onScreen);
}

/**
 * While `active`, the file this viewer shows counts as one that loops.
 * `length` is how long one loop takes in seconds, 0 until that is known.
 */
export function useLoopSource(active: boolean, length = 0) {
  useEffect(() => {
    if (!active) return undefined;
    const id = Symbol('loop source');
    sources.set(id, length);
    changed();
    return () => {
      sources.delete(id);
      changed();
    };
  }, [active, length]);
}

/** The length in seconds of each looping file on screen, 0 for one not known yet. */
export function useLoopLengths(): readonly number[] {
  return useSyncExternalStore(subscribe, () => lengths);
}

/**
 * How long one loop of a GIF takes in seconds: 0 while its frames are still
 * being read, null when it will not loop (one frame, no duration, or frames
 * that could not be read).
 */
export function gifLoopLength(
  metadata: { frameCount: number; duration: number } | null | undefined,
  settled: boolean
): number | null {
  if (!metadata) return settled ? null : 0;
  if (metadata.frameCount <= 1 || metadata.duration <= 0) return null;
  return metadata.duration / 1000;
}
