import { useContext, useEffect } from 'react';
import { useSelector } from '@xstate/react';
import { GlobalStateContext } from '../../state';
import { invoke } from '../../platform';
import { subscribeStream } from '../../stream-bus';
import type { RawSimilarSets } from '../../similar-sets';

/**
 * Loads the sets of look-alikes once the database is open, and again when the
 * job that builds them has finished. Not awaited by anything: the library
 * shows first and groups when they are there.
 */
export default function SimilarSetsLoader() {
  const { libraryService } = useContext(GlobalStateContext);
  // Minted each time a database has been opened.
  const opened = useSelector(
    libraryService,
    (state) => state.context.initSessionId
  );

  useEffect(() => {
    if (!opened) return undefined;
    let newest = 0;
    const load = async () => {
      newest += 1;
      const mine = newest;
      try {
        const answer = (await invoke('load-similar-sets', [])) as
          | (Omit<
              RawSimilarSets,
              'sets' | 'copies' | 'matches' | 'censored' | 'near'
            > & {
              sets: string | string[][];
              copies?: string | number[][];
              matches?: string | number[][];
              censored?: string | number[][];
              near?: string | RawSimilarSets['near'];
            })
          | undefined;
        // An older load, or one for a database closed since.
        if (!answer || mine !== newest) return;
        const parsed = <T,>(value: string | T): T =>
          typeof value === 'string' ? JSON.parse(value) : value;
        const sets = parsed(answer.sets);
        const copies = answer.copies && parsed(answer.copies);
        const matches = answer.matches && parsed(answer.matches);
        const censored = answer.censored && parsed(answer.censored);
        const near = answer.near && parsed(answer.near);
        libraryService.send({
          type: 'SIMILAR_SETS_LOADED',
          data: { ...answer, sets, copies, matches, censored, near },
        });
      } catch (err) {
        // Without sets every file is listed on its own.
        console.warn('Could not load the similar file groups:', err);
      }
    };
    load();
    const unsubscribe = subscribeStream((type) => {
      if (type === 'similar-sets-updated') load();
    });
    return () => {
      newest = -1;
      unsubscribe();
    };
  }, [opened, libraryService]);

  return null;
}
