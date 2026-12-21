import { useEffect, useRef } from 'react';
import { QueryClient, useQueryClient } from '@tanstack/react-query';
import { FileTypes, getFileType } from '../file-types';
import {
  fetchMediaPreview,
  getGifMetadata,
  hlsUrl,
  mediaUrl,
} from './platform';

// Loading a file before it is shown, so that showing it has nothing left to
// wait for. That only works by asking for exactly what the file's viewer will
// ask for: the same address, and the same lookups under the same names
// (prefetch.test.tsx compares each with the real viewer).

type ImageCache = 'thumbnail_path_1200' | 'thumbnail_path_600' | false;

/** How the detail pane shows its files, which decides what is asked for. */
export type PrefetchOptions = {
  /** The thumbnails it shows in place of the files, if any. */
  cache: ImageCache;
  /** Counts the times a file changed on disk, to get past the browser's cache. */
  version: number;
  useHLS: boolean;
};

/** A file to load ahead. A video's thumbnail is taken at its timeStamp. */
export type Ahead = { path: string; timeStamp?: number };

export type PlayerKind = 'video' | 'audio' | 'gif' | 'image';

/** Which viewer the detail pane shows a file in. Where it shows thumbnails a GIF's is a video. */
export function playerKind(path: string, cache: ImageCache): PlayerKind | null {
  if (getFileType(path, Boolean(cache)) === FileTypes.Video) return 'video';
  const type = getFileType(path);
  if (type === FileTypes.Audio) return 'audio';
  if (type !== FileTypes.Image) return null;
  return path.split('.').pop()?.toLowerCase() === 'gif' ? 'gif' : 'image';
}

/**
 * Whether a file can wait in a player of its own until it is shown: a video
 * played from its file. Not its thumbnail, which is loaded ahead like any
 * other, and not a stream, which is made on the server when asked for and is
 * not started for a file that may never be shown.
 */
export function canStandBy(
  path: string,
  { cache, useHLS }: Pick<PrefetchOptions, 'cache' | 'useHLS'>
): boolean {
  return playerKind(path, cache) === 'video' && !cache && !(useHLS && hlsUrl);
}

const HOUR = 1000 * 60 * 60;

// Held until it is let go: a picture nothing refers to can be dropped again
// before it is shown.
function loadPicture(address: string): () => void {
  const picture = new window.Image();
  picture.src = address;
  // Decoded as well where the browser can, which a large picture takes a
  // moment for. A picture that cannot be read fails again in its viewer.
  picture.decode?.().catch(() => undefined);
  return () => {
    picture.src = '';
  };
}

// A player nobody sees or hears. Players do not share what they have read, so
// this saves the reading of the file (the browser's cache on the web, the
// disk's in the desktop app), not the start of the player: for that the detail
// pane keeps the next video in the player that will show it (canStandBy), and
// only a second video ahead comes here. The browser stops reading ahead by
// itself once it has a stretch of the video.
function loadVideo(address: string): () => void {
  const player = document.createElement('video');
  player.muted = true;
  player.preload = 'auto';
  player.src = address;
  return () => {
    player.removeAttribute('src');
    player.load();
  };
}

/**
 * Starts loading a file the way its viewer will ask for it. The returned
 * function stops that, and lets go of what was loaded.
 */
export function prefetchFile(
  file: Ahead,
  { cache, version, useHLS }: PrefetchOptions,
  client: QueryClient
): () => void {
  const { path } = file;
  const kind = playerKind(path, cache);
  let wanted = true;
  let release = () => undefined as void;
  const load = (address: string) => {
    if (!wanted) return;
    release = kind === 'video' ? loadVideo(address) : loadPicture(address);
  };
  // The thumbnail's place is looked up first, under the name its viewer looks
  // it up by: the video's has the time the thumbnail is taken at in it.
  const loadThumbnail = (name: unknown[], timeStamp?: number) => {
    client
      .fetchQuery<string | null>(name, () =>
        fetchMediaPreview(path, cache, timeStamp)
      )
      .then((found) => found && load(mediaUrl(found, version)))
      .catch(() => undefined);
  };

  if (kind === 'video') {
    const startTime = file.timeStamp ?? 0;
    if (cache) {
      loadThumbnail(
        ['media', 'preview', path, cache, startTime, version],
        startTime
      );
    } else if (canStandBy(path, { cache, useHLS })) {
      load(mediaUrl(path, version));
    }
  } else if (kind === 'gif' || kind === 'image') {
    if (kind === 'gif') {
      // Autoplay counts a GIF's loops from its frames.
      client
        .prefetchQuery(['gif', 'metadata', path], () => getGifMetadata(path), {
          staleTime: Infinity,
          cacheTime: HOUR,
        })
        .catch(() => undefined);
    }
    if (cache) loadThumbnail(['media', 'preview', path, cache, version]);
    else load(mediaUrl(path, version));
  }
  // A sound file has nothing to wait for that is worth reading ahead.

  return () => {
    wanted = false;
    release();
  };
}

/**
 * Keeps the given files loading or loaded, each asked for once, and lets one
 * go when it is no longer among them.
 */
export function usePrefetch(files: Ahead[], options: PrefetchOptions): void {
  const client = useQueryClient();
  const held = useRef(new Map<string, () => void>());
  const { cache, version, useHLS } = options;
  const named = files.map(
    (file) =>
      `${file.path}\n${file.timeStamp ?? ''}\n${cache}\n${version}\n${useHLS}`
  );
  const names = named.join('\0');

  useEffect(() => {
    held.current.forEach((release, name) => {
      if (named.includes(name)) return;
      release();
      held.current.delete(name);
    });
    files.forEach((file, i) => {
      if (held.current.has(named[i])) return;
      held.current.set(
        named[i],
        prefetchFile(file, { cache, version, useHLS }, client)
      );
    });
    // `names` says all of it: the files and how they are shown.
  }, [names, client]);

  useEffect(
    () => () => {
      held.current.forEach((release) => release());
      held.current.clear();
    },
    []
  );
}
