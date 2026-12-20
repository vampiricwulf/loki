import { useContext, useEffect, useMemo, useRef, useState } from 'react';
import { useSelector } from '@xstate/react';
import { FileTypes, getFileType } from '../../../file-types';
import { GlobalStateContext } from '../../state';
import { mediaServerBase } from '../../platform';
import { lookAlikes } from '../../similar-sets';
import { Image } from '../media-viewers/image';
import { Video } from '../media-viewers/video';
import { barWindow, firstInSet, withoutCopies } from './similar-bar-items';
import './similar-bar.css';

// Moving through the library passes files faster than a lookup answers: only
// ask about the one the user rests on, after its image has had a head start.
const REST_MS = 300;
// How long the bar stays bright after a move.
const BRIGHT_MS = 1500;
const THUMB = 62; // thumbnail and gap, as in similar-bar.css
const MOST = 9;

type Props = {
  /** The library item that is open. */
  opened: string;
  /** Something else covers the picture: keep the place, show no bar. */
  covered?: boolean;
};

/**
 * The files similar to the open picture, as a faded column at its side.
 *
 * The stored sets (the Group Similar Files job) are there at once. The server
 * is then asked for the files similar to this very one, which also finds what
 * the job hasn't seen. Both go to the state machine as SIMILAR_FILES; it keeps
 * which of them is on screen, since everything that acts on the current file
 * needs to know.
 */
export default function SimilarBar({ opened, covered = false }: Props) {
  const { libraryService } = useContext(GlobalStateContext);
  const side = useSelector(
    libraryService,
    (state) => state.context.settings.similarBar
  );
  const threshold = useSelector(
    libraryService,
    (state) => state.context.settings.similarThreshold
  );
  const hide = useSelector(
    libraryService,
    (state) => state.context.settings.similarHide
  );
  const sets = useSelector(
    libraryService,
    (state) => state.context.similarSets
  );
  const authToken = useSelector(
    libraryService,
    (state) => state.context.authToken
  );
  const view = useSelector(
    libraryService,
    (state) => state.context.similarView
  );

  const [visible, setVisible] = useState(true);
  const [most, setMost] = useState(MOST);

  // A video's scan is one frame of it, which says too little.
  const applies = side !== 'off' && getFileType(opened) === FileTypes.Image;

  const stored = useMemo(
    // A set made with a lower percentage has files this one rules out, and
    // so have the files stored as looking like this one outside its set.
    // Those are here as well as in the server's answer, which stops at its
    // nearest hundred: a file the list put behind this one must show.
    () =>
      applies && sets && threshold <= sets.threshold
        ? lookAlikes(sets, opened)
        : [],
    [applies, opened, sets, threshold]
  );

  useEffect(() => {
    // Without the large image, the selected item is what everything acts on.
    if (!visible) {
      libraryService.send('SIMILAR_CLOSE');
      return undefined;
    }
    const show = (
      paths: string[],
      near?: Map<string, string>,
      censored?: Record<string, number>
    ) =>
      libraryService.send('SIMILAR_FILES', {
        opened,
        censored,
        paths:
          hide === 'matches' || hide === 'copies'
            ? withoutCopies(opened, paths, [
                (p) => firstInSet(sets, p, hide),
                (p) => near && (p === opened ? p : near.get(p)),
              ])
            : paths,
      });
    show(stored);
    if (!applies) return undefined;
    const controller = new AbortController();
    const timer = window.setTimeout(async () => {
      try {
        const res = await fetch(
          `${mediaServerBase}/api/similar-sets/near?path=${encodeURIComponent(
            opened
          )}&threshold=${threshold}`,
          {
            signal: controller.signal,
            credentials: 'include',
            headers: authToken ? { Authorization: `Bearer ${authToken}` } : {},
          }
        );
        if (!res.ok) return;
        const { items, censored } = (await res.json()) as {
          items: {
            path: string;
            copyOf?: string;
            matchOf?: string;
            censored?: number;
          }[];
          censored?: number;
        };
        if (controller.signal.aborted) return;
        const near = items.map((item) => item.path);
        const found = new Set(near);
        // An older server names no matches; its copies are still hidden.
        const firsts = new Map(
          items.map((i) => [
            i.path,
            (hide === 'matches' && i.matchOf) || i.copyOf || i.path,
          ])
        );
        // An older server says nothing of how censored they are.
        const levels = Object.fromEntries(
          [{ path: opened, censored }, ...items].flatMap((i) =>
            typeof i.censored === 'number' ? [[i.path, i.censored]] : []
          )
        );
        show([...near, ...stored.filter((p) => !found.has(p))], firsts, levels);
      } catch {
        // No server, or the user moved on: the stored set stands.
      }
    }, REST_MS);
    return () => {
      window.clearTimeout(timer);
      controller.abort();
    };
  }, [
    applies,
    opened,
    stored,
    sets,
    hide,
    threshold,
    authToken,
    visible,
    libraryService,
  ]);

  useEffect(
    () => () => {
      libraryService.send('SIMILAR_CLOSE');
    },
    [libraryService]
  );

  const areaRef = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const area = areaRef.current;
    if (!area) return undefined;
    const observer = new ResizeObserver(() => {
      // The list can take the whole window; the large image is still mounted.
      setVisible(area.clientWidth > 0);
      const fit = Math.floor((area.clientHeight * 0.9) / THUMB);
      setMost(Math.max(1, Math.min(MOST, fit)));
    });
    observer.observe(area);
    return () => observer.disconnect();
  }, []);

  const current = view?.shown?.path ?? opened;
  const [bright, setBright] = useState(false);
  const lastOpened = useRef(opened);
  useEffect(() => {
    const moved = lastOpened.current === opened;
    lastOpened.current = opened;
    if (!moved) {
      setBright(false);
      return undefined;
    }
    setBright(true);
    const timer = window.setTimeout(() => setBright(false), BRIGHT_MS);
    return () => window.clearTimeout(timer);
  }, [current, opened]);

  const paths =
    applies && !covered && view?.opened === opened && view.paths.length > 1
      ? barWindow(view.paths, view.paths.indexOf(current), most)
      : [];
  const stop = (e: React.SyntheticEvent) => e.stopPropagation();

  return (
    <div className="SimilarBarArea" ref={areaRef}>
      {paths.length > 0 ? (
        <div
          className={`SimilarBar ${side}${bright ? ' bright' : ''}`}
          role="group"
          aria-label="Similar images"
          // The picture behind it turns the page on a click and is dragged.
          onClick={stop}
          onDoubleClick={stop}
          onMouseDown={stop}
          onPointerDown={stop}
        >
          {paths.map((path) => {
            // A GIF's thumbnail is a short MP4, which an <img> can't show.
            const Preview =
              getFileType(path, true) === FileTypes.Video ? Video : Image;
            return (
              <button
                type="button"
                key={path}
                className={path === current ? 'current' : ''}
                aria-current={path === current}
                title={path}
                onClick={(e) => {
                  // A focused button would take the next press of the space bar.
                  e.currentTarget.blur();
                  libraryService.send('SIMILAR_SHOW', { path });
                }}
              >
                <Preview
                  path={path}
                  scaleMode="cover"
                  orientation="unknown"
                  cache="thumbnail_path_600"
                />
              </button>
            );
          })}
        </div>
      ) : null}
    </div>
  );
}
