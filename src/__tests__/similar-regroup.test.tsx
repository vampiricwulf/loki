import { act, fireEvent, render, screen } from '@testing-library/react';

const mockSend = jest.fn();
const mockContext: any = {};
jest.mock('@xstate/react', () => ({
  useSelector: (_s: unknown, selector: any) =>
    selector({ context: mockContext }),
}));
jest.mock('../renderer/state', () => ({
  __esModule: true,
  GlobalStateContext: jest
    .requireActual('react')
    .createContext({ libraryService: { send: mockSend } }),
}));
jest.mock('../renderer/platform', () => ({
  __esModule: true,
  mediaServerBase: 'http://server',
}));
(AbortSignal as any).timeout = () => new AbortController().signal;

import SimilarRegroup from '../renderer/components/controls/similar-regroup';

const fetchMock = jest.fn();
beforeEach(() => {
  mockSend.mockClear();
  fetchMock.mockReset().mockResolvedValue({ ok: true });
  (global as any).fetch = fetchMock;
  Object.assign(mockContext, {
    settings: { similarThreshold: 95 },
    similarSets: { runAt: 1, threshold: 98 },
    authToken: 't',
    canWrite: true,
  });
});

test('offers to group again when the groups were made with another percentage', async () => {
  render(<SimilarRegroup />);
  expect(screen.getByText(/made at 98%/)).toBeTruthy();
  await act(async () => {
    fireEvent.click(screen.getByText('Regroup at 95%'));
  });
  const [url, init] = fetchMock.mock.calls[0];
  expect(url).toBe('http://server/create');
  // As a field: the last word of an input is taken for the job's target.
  expect(JSON.parse(init.body)).toEqual({
    input: 'group-similar',
    fields: { threshold: '95' },
  });
});

test('says so when there are no groups yet', () => {
  mockContext.similarSets = { runAt: 0, threshold: 0 };
  render(<SimilarRegroup />);
  expect(screen.getByText('Group at 95%')).toBeTruthy();
});

test('a job that could not start is reported', async () => {
  fetchMock.mockRejectedValue(new Error('offline'));
  render(<SimilarRegroup />);
  await act(async () => {
    fireEvent.click(screen.getByText('Regroup at 95%'));
  });
  expect(mockSend).toHaveBeenCalledWith(
    expect.objectContaining({ type: 'ADD_TOAST' })
  );
});

test('is not there when the percentages agree, and has no button for viewers', () => {
  mockContext.settings = { similarThreshold: 98 };
  const { container, rerender } = render(<SimilarRegroup />);
  expect(container.textContent).toBe('');
  mockContext.settings = { similarThreshold: 95 };
  mockContext.canWrite = false;
  rerender(<SimilarRegroup />);
  expect(screen.getByText(/made at 98%/)).toBeTruthy();
  expect(screen.queryByRole('button')).toBeNull();
});
