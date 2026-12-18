import { useContext, useState } from 'react';
import { useSelector } from '@xstate/react';
import { GlobalStateContext } from '../../state';
import { mediaServerBase } from '../../platform';

/**
 * Under the Similarity setting: the groups in the library are stored ones, so
 * a new percentage only reaches them when the job runs again.
 */
export default function SimilarRegroup() {
  const { libraryService } = useContext(GlobalStateContext);
  const wanted = useSelector(
    libraryService,
    (state) => state.context.settings.similarThreshold
  );
  const sets = useSelector(
    libraryService,
    (state) => state.context.similarSets
  );
  const authToken = useSelector(
    libraryService,
    (state) => state.context.authToken
  );
  const canWrite = useSelector(
    libraryService,
    (state) => state.context.canWrite
  );
  const [starting, setStarting] = useState(false);

  const grouped = !!sets?.runAt;
  if (!sets || (grouped && sets.threshold === wanted)) return null;

  const regroup = async () => {
    setStarting(true);
    try {
      const headers: HeadersInit = { 'Content-Type': 'application/json' };
      if (authToken) headers.Authorization = `Bearer ${authToken}`;
      const res = await fetch(`${mediaServerBase}/create`, {
        method: 'POST',
        headers,
        body: JSON.stringify({
          input: 'group-similar',
          fields: { threshold: String(wanted) },
        }),
        signal: AbortSignal.timeout(10000),
        redirect: 'error',
      });
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
    } catch {
      libraryService.send({
        type: 'ADD_TOAST',
        data: {
          type: 'error',
          title: 'Could not start grouping',
          message: 'Is the media server running, and are you signed in?',
        },
      });
    }
    setStarting(false);
  };

  return (
    <div className="Setting">
      <div className="menuLabel">
        {grouped
          ? `Library groups were made at ${sets.threshold}%`
          : 'The library has not been grouped yet'}
      </div>
      {canWrite ? (
        <div className="menuSection">
          <button
            type="button"
            className="menuButton"
            disabled={starting}
            onClick={regroup}
          >
            {grouped ? 'Regroup' : 'Group'} at {wanted}%
          </button>
        </div>
      ) : null}
    </div>
  );
}
