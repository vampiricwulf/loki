// The search line as it is used: typing, suggestions, keys, chips, clicks.
import { act, fireEvent, render, screen } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';

const TAGS = [
  { label: 'smile', category: 'Suggested' },
  { label: 'smirk', category: 'Suggested' },
  { label: 'long hair', category: 'Suggested' },
  { label: 'Anna Lee', category: 'People' },
  { label: 'announcement', category: 'Suggested' },
];
const CATEGORIES = [{ label: 'People' }, { label: 'Suggested' }];
const mockInvoke = jest.fn(async (channel: string): Promise<unknown> => {
  if (channel === 'load-categories') return CATEGORIES;
  if (channel === 'load-all-tags') return TAGS;
  return [];
});

const mockContext: any = {};
const mockListeners = new Set<() => void>();
jest.mock('@xstate/react', () => {
  const React = require('react');
  return {
    useSelector: (_service: any, selector: any) => {
      const [, force] = React.useReducer((n: number) => n + 1, 0);
      React.useEffect(() => {
        mockListeners.add(force);
        return () => {
          mockListeners.delete(force);
        };
      }, []);
      return selector({ matches: () => false, context: mockContext });
    },
  };
});
jest.mock('../renderer/state', () => {
  const React = require('react');
  return {
    __esModule: true,
    GlobalStateContext: React.createContext({ libraryService: {} }),
  };
});
jest.mock('../renderer/platform', () => ({
  __esModule: true,
  invoke: (channel: string) => mockInvoke(channel),
  mediaUrl: (p: string) => p,
}));
jest.mock('../renderer/hooks/useVisualSearchAvailable', () => ({
  __esModule: true,
  default: () => true,
}));

import CommandPaletteSearch from '../renderer/components/controls/command-palette-search';
import {
  discardDraft,
  queryFromLine,
  setLineContext,
} from '../renderer/query/line-draft';

const send = jest.fn();
const service = { send } as any;
const chip = { type: 'visual', value: 'cats', exclude: false } as const;

const setQuery = (line: string, chips: any[] = []) => {
  mockContext.query = queryFromLine(line, { predicates: chips });
  mockContext.settledQuery = mockContext.query;
  mockListeners.forEach((l) => l());
};

beforeEach(() => {
  jest.useFakeTimers();
  send.mockClear();
  discardDraft();
  setLineContext(CATEGORIES, TAGS);
  Object.assign(mockContext, {
    queryStartedAt: 0,
    settings: { filteringMode: 'AND', applyTagPreview: false },
    initSessionId: 's1',
    queryHistory: [],
    currentStateType: 'fs',
    library: [],
    previousLibrary: [],
    initialFile: '/test/folder',
    previousInitialFile: '',
    authToken: 't',
  });
  setQuery('');
});
afterEach(() => {
  jest.useRealTimers();
});

const settle = () =>
  act(async () => {
    for (let i = 0; i < 5; i += 1) {
      jest.advanceTimersByTime(100);
      // eslint-disable-next-line no-await-in-loop
      await Promise.resolve();
    }
  });
async function open() {
  const utils = render(
    <QueryClientProvider client={new QueryClient()}>
      <CommandPaletteSearch
        libraryService={service}
        currentItem={{ path: 'D:\\a.jpg' }}
      />
    </QueryClientProvider>
  );
  await settle();
  return utils;
}
const input = () => screen.getByRole('textbox') as HTMLInputElement;
async function type(value: string) {
  fireEvent.change(input(), {
    target: { value, selectionStart: value.length, selectionEnd: value.length },
  });
  await settle();
}
const key = (k: string) => fireEvent.keyDown(input(), { key: k });
const rows = (c: HTMLElement) =>
  [...c.querySelectorAll('.suggestion-tag .suggestion-value')].map(
    (r) => r.textContent
  );
const ran = () =>
  send.mock.calls
    .filter(([e]) => e.type === 'APPLY_QUERY_STATE')
    .map(([e]) => e.data);

it('shows the running search as editable text', async () => {
  setQuery('smile$ -"long hair"');
  await open();
  expect(input().value).toBe('smile$ -"long hair"');
});

it('suggests tags from every category for the term being typed', async () => {
  const { container } = await open();
  await type('long_hair$ -smi');
  expect(rows(container)).toEqual(['smile', 'smirk']);
  await type('long ha');
  expect(rows(container)[0]).toBe('long hair');
});

it('a namespace limits the suggestions to it', async () => {
  const { container } = await open();
  await type('people:ann');
  expect(rows(container)).toEqual(['Anna Lee']);
});

it('Enter runs the line when nothing is highlighted', async () => {
  const { container } = await open();
  await type('-smi');
  expect(container.querySelector('.highlighted')).toBeNull();
  key('Enter');
  await settle();
  expect(ran()).toEqual([
    {
      text: '-smi',
      predicates: [{ type: 'term', value: 'smi', exclude: true }],
    },
  ]);
  expect(rows(container)).toEqual([]);
});

it.each(['Enter', 'Tab'])(
  '%s takes a highlighted suggestion without running',
  async (k) => {
    const { container } = await open();
    await type('-smi');
    key('ArrowDown');
    expect(container.querySelector('.highlighted')?.textContent).toContain(
      'smile'
    );
    key(k);
    await settle();
    expect(input().value).toBe('-smile$ ');
    expect(ran()).toEqual([]);
    expect(rows(container)).toEqual([]);
    key('Enter');
    await settle();
    expect(ran()[0].predicates).toEqual([
      { type: 'tag', value: 'smile', exclude: true },
    ]);
  }
);

it('a click takes a suggestion for all the words it completes', async () => {
  const { container } = await open();
  await type('smile$ long ha');
  fireEvent.click(container.querySelector('.suggestion-tag')!);
  expect(input().value).toBe('smile$ "long hair$" ');
});

it('a highlight does not survive more typing', async () => {
  const { container } = await open();
  await type('smi');
  key('ArrowDown');
  await type('smir');
  expect(container.querySelector('.highlighted')).toBeNull();
  fireEvent.change(input(), { target: { value: 'ann' } });
  // Results for "ann" haven't arrived: nothing to move to yet.
  key('ArrowDown');
  key('Enter');
  await settle();
  expect(ran()[0].text).toBe('ann');
});

it('category suggestions follow the term at once', async () => {
  const { container } = await open();
  const categories = () =>
    container.querySelectorAll('.suggestion-row-category').length;
  await type('peo');
  expect(categories()).toBe(1);
  fireEvent.change(input(), { target: { value: 'peox' } });
  expect(categories()).toBe(0);
  key('ArrowUp');
  key('Enter');
  await settle();
  expect(ran()[0].text).toBe('peox');
});

it('Escape closes the list first, then the palette', async () => {
  const { container } = await open();
  await type('smi');
  key('Escape');
  expect(rows(container)).toEqual([]);
  expect(input().value).toBe('smi');
  expect(send).not.toHaveBeenCalledWith('HIDE_COMMAND_PALETTE');
  key('Escape');
  expect(send).toHaveBeenCalledWith('HIDE_COMMAND_PALETTE');
});

it('running an empty line goes back to the previous library', async () => {
  setQuery('smile$');
  await open();
  await type('');
  key('Enter');
  await settle();
  expect(ran()).toEqual([{ text: '', predicates: [] }]);
});

it('keeps similarity chips, and only those, as chips', async () => {
  setQuery('smile$ long', [chip]);
  const { container } = await open();
  expect(container.querySelectorAll('.query-chip')).toHaveLength(1);
  await type('smirk$');
  key('Enter');
  await settle();
  expect(ran()[0].predicates).toEqual([
    { type: 'tag', value: 'smirk', exclude: false },
    chip,
  ]);
});

it('search by meaning adds a chip and leaves the line alone', async () => {
  setQuery('smile$');
  const { container } = await open();
  fireEvent.click(container.querySelector('.query-input-meaning')!);
  expect(input().value).toBe('');
  await type('a red car');
  key('Enter');
  await settle();
  expect(send).toHaveBeenCalledWith({
    type: 'ADD_PREDICATE',
    data: {
      predicate: { type: 'visual', value: 'a red car', exclude: false },
      keepLine: true,
    },
  });
  fireEvent.click(container.querySelector('.query-input-meaning')!);
  expect(input().value).toBe('smile$');
});

it('says how short words were read', async () => {
  setQuery('big dress');
  const { container } = await open();
  expect(container.textContent).toContain('Searched as "big dress"');
});

it('closing the palette drops text that was not run', async () => {
  const { unmount } = await open();
  await type('smi');
  unmount();
  await open();
  expect(input().value).toBe('');
});

it('a line with nothing to search for leaves a folder as it is', async () => {
  await open();
  await type('-');
  key('Enter');
  await settle();
  expect(ran()).toEqual([]);
  expect(input().value).toBe('');
});

it('lists only categories after in:, and only orientations after orientation:', async () => {
  const { container } = await open();
  const all = () =>
    [...container.querySelectorAll('.suggestion-row')].map((r) =>
      r.textContent?.replace(/\d.*$/, '')
    );
  await type('in:');
  expect(all()).toEqual(['in:People', 'in:Suggested']);
  await type('in:peo');
  expect(all()).toEqual(['in:People']);
  key('ArrowDown');
  key('Enter');
  expect(input().value).toBe('in:people ');
  await type('orientation:');
  expect(all()).toEqual([
    'orientation:landscape',
    'orientation:portrait',
    'orientation:square',
  ]);
});

it('waits for the tag list before running an exact tag', async () => {
  setLineContext(undefined, undefined);
  let release: (v: unknown) => void = () => undefined;
  mockInvoke.mockImplementation(async (channel: string) =>
    channel === 'load-all-tags'
      ? new Promise((r) => {
          release = r;
        })
      : CATEGORIES
  );
  await open();
  await type('SMILE$');
  key('Enter');
  await settle();
  expect(ran()).toEqual([]);
  release(TAGS);
  await settle();
  expect(ran()[0].predicates).toEqual([
    { type: 'tag', value: 'smile', exclude: false },
  ]);
});
