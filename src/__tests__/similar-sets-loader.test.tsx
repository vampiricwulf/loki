import { act, render } from '@testing-library/react';

const mockSend = jest.fn();
const mockInvoke = jest.fn();
jest.mock('@xstate/react', () => ({
  useSelector: (_s: unknown, selector: any) =>
    selector({ context: { initSessionId: 'opened' } }),
}));
jest.mock('../renderer/state', () => ({
  __esModule: true,
  GlobalStateContext: jest
    .requireActual('react')
    .createContext({ libraryService: { send: mockSend } }),
}));
jest.mock('../renderer/platform', () => ({
  __esModule: true,
  invoke: (...args: unknown[]) => mockInvoke(...args),
}));
jest.mock('../renderer/stream-bus', () => ({
  __esModule: true,
  subscribeStream: () => () => undefined,
}));

import SimilarSetsLoader from '../renderer/components/layout/similar-sets-loader';

// The desktop app answers with JSON text, the server with the lists.
test.each([
  ['text', (v: unknown) => JSON.stringify(v)],
  ['lists', (v: unknown) => v],
])(
  'sets, copies, matches and look-alikes elsewhere arrive as lists from %s',
  async (_, as) => {
    mockSend.mockClear();
    const near = {
      paths: ['c', 'd'],
      ids: [1, 2],
      ranks: [1, 2],
      lists: [[2], []],
    };
    mockInvoke.mockResolvedValue({
      runAt: 1,
      threshold: 98,
      sets: as([['a', 'b', 'c']]),
      copies: as([[0, 0, 2]]),
      matches: as([[0, 1, 0]]),
      near: as(near),
    });
    render(<SimilarSetsLoader />);
    await act(() => Promise.resolve());
    expect(mockSend).toHaveBeenCalledWith({
      type: 'SIMILAR_SETS_LOADED',
      data: {
        runAt: 1,
        threshold: 98,
        sets: [['a', 'b', 'c']],
        copies: [[0, 0, 2]],
        matches: [[0, 1, 0]],
        near,
      },
    });
  }
);
