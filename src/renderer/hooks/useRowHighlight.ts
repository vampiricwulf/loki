// Keyboard highlight over the rows under the search line. Nothing is
// highlighted until an arrow key asks for it, so Enter runs the search.
import { useCallback, useEffect, useState } from 'react';

export function useRowHighlight<T extends { key: string }>(
  rows: T[],
  resetOn: unknown
) {
  const [key, setKey] = useState<string | null>(null);
  useEffect(() => setKey(null), [resetOn]);

  const index = rows.findIndex((r) => r.key === key);
  const move = useCallback(
    (delta: 1 | -1) => {
      if (rows.length === 0) return;
      let next = index + delta;
      if (index < 0) next = delta === 1 ? 0 : rows.length - 1;
      setKey(rows[(next + rows.length) % rows.length].key);
    },
    [rows, index]
  );
  return {
    highlighted: index < 0 ? null : rows[index],
    move,
    clear: useCallback(() => setKey(null), []),
  };
}
