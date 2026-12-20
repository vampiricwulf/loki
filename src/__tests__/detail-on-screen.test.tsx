import { render } from '@testing-library/react';

// The detail pane says which file autoplay times: the listed one, also while a
// look-alike from the side bar is shown in its place, or the file of a peek.

// Mutable holders read lazily inside the mock factories (assigned before render).
let mockState: any;
let mockLibrary: any[] = [];
const mockSend = jest.fn();

jest.mock('@xstate/react', () => ({
  // Ignore the equality fn; just run the selector against our fake state.
  useSelector: (_service: any, selector: any) => selector(mockState),
}));

jest.mock('../renderer/state', () => {
  const React = require('react');
  return {
    __esModule: true,
    GlobalStateContext: React.createContext({
      libraryService: { send: (...args: any[]) => mockSend(...args) },
    }),
  };
});

// `filter` produces the working list the item selector cycles through.
jest.mock('renderer/filter', () => ({
  __esModule: true,
  default: () => mockLibrary,
}));

jest.mock('react-scroll-ondrag', () => ({
  __esModule: true,
  default: () => ({ events: {} }),
}));

jest.mock('renderer/hooks/useMediaDimensions', () => ({
  __esModule: true,
  default: () => ({ orientation: 'landscape' }),
}));

jest.mock('renderer/hooks/useTagDrop', () => ({
  __esModule: true,
  default: () => ({ drop: () => undefined }),
}));

jest.mock('../file-types', () => ({
  __esModule: true,
  FileTypes: {
    Video: 'video',
    Image: 'image',
    Audio: 'audio',
    Document: 'document',
    Archive: 'archive',
    Other: 'other',
  },
  getFileType: () => 'image',
}));

// Stub the media viewers / child UI so the test doesn't pull their heavy deps.
jest.mock('../renderer/components/media-viewers/image', () => ({
  __esModule: true,
  Image: () => null,
}));
jest.mock('../renderer/components/media-viewers/animated-gif', () => ({
  __esModule: true,
  AnimatedGif: () => null,
}));
jest.mock('../renderer/components/media-viewers/video', () => ({
  __esModule: true,
  Video: () => null,
}));
jest.mock('../renderer/components/media-viewers/audio', () => ({
  __esModule: true,
  Audio: () => null,
}));
jest.mock('../renderer/components/controls/video-controls', () => ({
  __esModule: true,
  default: () => null,
}));
jest.mock('../renderer/components/metadata/tags', () => ({
  __esModule: true,
  default: () => null,
}));
jest.mock('../renderer/components/elo/BattleMode', () => ({
  __esModule: true,
  default: () => null,
}));

const mockUsePrefetch = jest.fn();
jest.mock('../renderer/prefetch', () => ({
  ...jest.requireActual('../renderer/prefetch'),
  usePrefetch: (files: unknown[], options: unknown) =>
    mockUsePrefetch(files, options),
}));

import { Detail } from '../renderer/components/detail/detail';
import { setDetailPeek } from '../renderer/detail-peek';
import { useOnScreen } from '../renderer/on-screen';

let named: string | null = null;
function Probe() {
  named = useOnScreen();
  return null;
}

const state = (similarView: unknown = null) => ({
  context: {
    libraryLoadId: 'id',
    textFilter: '',
    library: [],
    cursor: 0,
    pictureOpen: true,
    similarView,
    settings: {
      controlMode: 'mouse',
      comicMode: false,
      battleMode: false,
      showControls: true,
      showTags: 'none',
      showFileInfo: 'none',
      filters: {},
      sortBy: 'name',
      scaleMode: 'cover',
      detailImageCache: false,
    },
  },
});

const show = (offset = 0) =>
  render(
    <>
      <Detail offset={offset} />
      <Probe />
    </>
  );

beforeAll(() => {
  (global as any).ResizeObserver = class {
    observe() {
      /* no-op */
    }
    unobserve() {
      /* no-op */
    }
    disconnect() {
      /* no-op */
    }
  };
});

beforeEach(() => {
  mockLibrary = [
    { path: '/a.jpg', timeStamp: 0 },
    { path: '/z.jpg', timeStamp: 0 },
  ];
});

afterEach(() => {
  setDetailPeek(null);
});

describe('the file the detail pane names for autoplay', () => {
  it('is the listed one', () => {
    mockState = state();
    show();
    expect(named).toBe('/a.jpg\n0');
  });

  it('stays the listed one while a look-alike is shown in its place', () => {
    mockState = state({
      opened: '/a.jpg',
      paths: ['/a.jpg', '/b.jpg'],
      shown: { path: '/b.jpg', mtimeMs: 0 },
    });
    const { container } = show();
    expect(container.querySelector('.Detail')).not.toBeNull();
    expect(named).toBe('/a.jpg\n0');
  });

  it('is the file of a peek', () => {
    mockState = state();
    setDetailPeek('/peek.jpg');
    show();
    expect(named).toBe('/peek.jpg\n');
  });

  it('is not said by a second pane', () => {
    mockState = state();
    show(1);
    expect(named).toBeNull();
  });
});

describe('the files the detail pane loads ahead for autoplay', () => {
  const playing = () => {
    const made = state();
    Object.assign(made.context.settings, {
      autoPlay: true,
      detailImageCache: 'thumbnail_path_1200',
      useHLS: true,
    });
    return made;
  };
  const asked = () => mockUsePrefetch.mock.calls.pop();

  it('are the next ones, as this pane would show them', () => {
    mockState = playing();
    show();
    expect(asked()).toEqual([
      [{ path: '/z.jpg', timeStamp: 0 }],
      { cache: 'thumbnail_path_1200', version: 0, useHLS: true },
    ]);
  });

  it('are none without autoplay', () => {
    mockState = state();
    show();
    expect(asked()[0]).toEqual([]);
  });

  it('are none in a second pane', () => {
    mockState = playing();
    show(1);
    expect(asked()[0]).toEqual([]);
  });

  it('are none behind a peek, which stops autoplay', () => {
    mockState = playing();
    setDetailPeek('/peek.jpg');
    show();
    expect(asked()[0]).toEqual([]);
  });
});
