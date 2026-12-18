// The sidebar around the search line: its tag list follows the term being
// typed only while the line has unrun edits.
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

jest.mock('react-tooltip', () => ({ Tooltip: () => null }));
jest.mock('../renderer/components/taxonomy/tag', () => ({
  __esModule: true,
  default: () => null,
}));
jest.mock('../renderer/components/taxonomy/virtualized-tag-grid', () => ({
  __esModule: true,
  default: ({ tags }: any) => (
    <div data-testid="grid">{tags.map((t: any) => t.label).join()}</div>
  ),
}));
jest.mock('../renderer/components/taxonomy/tag-list-view', () => ({
  __esModule: true,
  default: ({ tags }: any) => (
    <div data-testid="grid">{tags.map((t: any) => t.label).join()}</div>
  ),
}));
jest.mock('../renderer/components/taxonomy/grouped-tag-view', () => ({
  __esModule: true,
  default: () => null,
}));
jest.mock('../renderer/components/taxonomy/tag-group-modal', () => ({
  __esModule: true,
  default: () => null,
}));
jest.mock('../renderer/components/taxonomy/tag-group-actions', () => ({
  setCategoryTagGrouping: jest.fn(),
}));
jest.mock('../renderer/components/taxonomy/new-tag-modal', () => ({
  __esModule: true,
  default: () => null,
}));
jest.mock('../renderer/components/taxonomy/new-category-modal', () => ({
  __esModule: true,
  default: () => null,
}));
jest.mock('../renderer/components/taxonomy/duplicates-grid', () => ({
  __esModule: true,
  DUPLICATES_CATEGORY: 'Duplicates',
  default: () => null,
}));
jest.mock('../renderer/components/taxonomy/people-grid', () => ({
  __esModule: true,
  PEOPLE_CATEGORY: 'People',
  PeopleSearchResults: () => null,
  NewPersonModal: () => null,
  usePeople: () => ({ data: [] }),
  default: () => null,
}));
jest.mock('../renderer/components/taxonomy/category', () => ({
  __esModule: true,
  SystemCategoryIcon: () => null,
  default: ({ category, setActiveCategory }: any) => (
    <button type="button" onClick={() => setActiveCategory(category.label)}>
      {category.label}
    </button>
  ),
}));
import Taxonomy from '../renderer/components/taxonomy/taxonomy';
import { GlobalStateContext } from '../renderer/state';
import {
  discardDraft,
  queryFromLine,
  setLineContext,
} from '../renderer/query/line-draft';

const send = jest.fn();
const service = { send } as any;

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
    dbQuery: { tags: [] },
    activeCategory: '',
    canWrite: true,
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
      <GlobalStateContext.Provider value={{ libraryService: service } as any}>
        <Taxonomy />
      </GlobalStateContext.Provider>
    </QueryClientProvider>
  );
  await settle();
  // Focusing the box is what loads the tags.
  fireEvent.focus(input());
  await settle();
  return utils;
}
const input = () =>
  screen.getByPlaceholderText('Search & filter') as HTMLInputElement;
async function type(value: string) {
  fireEvent.change(input(), {
    target: { value, selectionStart: value.length, selectionEnd: value.length },
  });
  await settle();
}
const key = (k: string) => fireEvent.keyDown(input(), { key: k });
const listed = () =>
  screen
    .queryAllByTestId('grid')
    .map((g) => g.textContent)
    .join();

it('lists the tags that finish the term being typed', async () => {
  setQuery('smile$');
  await open();
  expect(input().value).toBe('smile$');
  expect(listed()).not.toContain('smirk');
  await type('smile$ -smi');
  expect(listed()).toBe('smile,smirk');
});

it.each([
  ['running the line', () => key('Enter')],
  ['Escape', () => key('Escape')],
  [
    'choosing a category',
    () =>
      fireEvent.click(screen.getByText('Suggested', { selector: 'button' })),
  ],
])('%s ends that and keeps the text', async (_name, act_) => {
  await open();
  await type('smi');
  expect(listed()).toContain('smirk');
  act_();
  await settle();
  expect(listed()).not.toContain('smirk');
  expect(input().value).toBe('smi');
});

it('the arrow keys reach the suggestions here too', async () => {
  const { container } = await open();
  await type('~smi');
  key('ArrowDown');
  key('ArrowDown');
  expect(container.querySelector('.highlighted')?.textContent).toContain(
    'smirk'
  );
  key('Tab');
  expect(input().value).toBe('~smirk$ ');
});

it('shows suggestions for what was typed before the tags arrived', async () => {
  let release: (v: unknown) => void = () => undefined;
  mockInvoke.mockImplementation(async (channel: string) => {
    if (channel === 'load-categories') return CATEGORIES;
    if (channel !== 'load-all-tags') return [];
    return new Promise((r) => {
      release = r;
    });
  });
  const { container } = await open();
  await type('smi');
  release(TAGS);
  await settle();
  await settle();
  expect(listed()).toBe('smile,smirk');
  key('ArrowDown');
  expect(container.querySelector('.highlighted')?.textContent).toContain(
    'smile'
  );
});
