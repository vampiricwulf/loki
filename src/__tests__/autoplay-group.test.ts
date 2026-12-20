import { autoPlayGroup, autoPlayNext } from '../renderer/autoplay-group';
import { indexSimilarSets } from '../renderer/similar-sets';

// The files autoplay plays in place of a listed picture: what the side bar
// holds for it, while the list has look-alikes folded into one item.

const context = (changes: Record<string, unknown> = {}): any => ({
  libraryLoadId: 'group',
  textFilter: '',
  library: [
    { path: 'a.png', mtimeMs: 1 },
    { path: 'b.png', mtimeMs: 2 },
    { path: 'c.png', mtimeMs: 3 },
  ],
  settings: { filters: 'static', sortBy: 'name', groupSimilar: true },
  similarSets: indexSimilarSets({
    runAt: 1,
    threshold: 98,
    sets: [['a.png', 'b.png']],
  }),
  cursor: 0,
  pictureOpen: true,
  similarView: {
    opened: 'a.png',
    paths: ['a.png', 'b.png', 'x.png'],
    shown: null,
  },
  ...changes,
});

describe('the group autoplay plays', () => {
  it('is the side bar of the listed picture, which is on screen first', () => {
    expect(autoPlayGroup(context())).toEqual({
      paths: ['a.png', 'b.png', 'x.png'],
      at: 0,
    });
  });

  it('says which of them is on screen', () => {
    const shown = context();
    shown.similarView.shown = { path: 'x.png', mtimeMs: 0 };
    expect(autoPlayGroup(shown)?.at).toBe(2);
  });

  it('is none without a side bar', () => {
    expect(autoPlayGroup(context({ similarView: null }))).toBeNull();
    expect(autoPlayGroup(context({ pictureOpen: false }))).toBeNull();
  });

  it('is none for a picture with no look-alikes', () => {
    const alone = context();
    alone.similarView.paths = ['a.png'];
    expect(autoPlayGroup(alone)).toBeNull();
  });

  it('is none while the bar still holds the files of the item before', () => {
    // The cursor is on c.png, the second listed item.
    expect(autoPlayGroup(context({ cursor: 1 }))).toBeNull();
  });

  it('is none when every look-alike has its own place in the list', () => {
    const settings = { filters: 'static', sortBy: 'name', groupSimilar: false };
    expect(autoPlayGroup(context({ settings }))).toBeNull();
    const compared = {
      filters: 'static',
      sortBy: 'similarity',
      groupSimilar: true,
    };
    expect(autoPlayGroup(context({ settings: compared }))).toBeNull();
  });
});

// Sets are ordered least censored first, so an item that is not censored can
// have censored versions of itself behind it. Those are not played.
describe('the censored files of a picture that is not', () => {
  const told = (censored: number[], more: Record<string, unknown> = {}) =>
    context({
      similarSets: indexSimilarSets({
        runAt: 1,
        threshold: 98,
        sets: [['a.png', 'b.png']],
        censored: [censored],
      }),
      ...more,
    });

  it('are left out, and a file nothing is known of stays', () => {
    expect(autoPlayGroup(told([0, 2]))).toEqual({
      paths: ['a.png', 'x.png'],
      at: 0,
    });
    expect(autoPlayGroup(told([0, 1]))?.paths).toEqual(['a.png', 'x.png']);
  });

  it('go by what the live lookup said before the stored sets', () => {
    const looked = told([0, 2]);
    looked.similarView.censored = { 'b.png': 0, 'x.png': 1 };
    expect(autoPlayGroup(looked)?.paths).toEqual(['a.png', 'b.png']);
  });

  it('are played like the others when the picture is censored itself', () => {
    expect(autoPlayGroup(told([1, 2]))?.paths).toEqual([
      'a.png',
      'b.png',
      'x.png',
    ]);
    const looked = told([0, 2]);
    looked.similarView.censored = { 'a.png': 2 };
    expect(autoPlayGroup(looked)?.paths).toHaveLength(3);
  });

  it('are played when nothing is known of the picture', () => {
    const looked = context();
    looked.similarView.censored = { 'b.png': 2 };
    expect(autoPlayGroup(looked)?.paths).toHaveLength(3);
  });

  it('leave nothing to play when they are all it has', () => {
    const only = told([0, 2]);
    only.similarView.paths = ['a.png', 'b.png'];
    expect(autoPlayGroup(only)).toBeNull();
  });

  it('are passed by from one the user moved to', () => {
    const on = (path: string) => {
      const moved = told([0, 2]);
      moved.similarView.paths = ['a.png', 'x.png', 'b.png', 'y.png'];
      moved.similarView.shown = { path, mtimeMs: 0 };
      return autoPlayGroup(moved);
    };
    // b.png is on screen and is none of them: y.png comes next, after x.png.
    expect(on('b.png')).toEqual({ paths: ['a.png', 'x.png', 'y.png'], at: 1 });
    expect(on('x.png')?.at).toBe(1);
    expect(on('y.png')?.at).toBe(2);
  });

  it('are played after all when the setting says not to skip them', () => {
    const settings = {
      filters: 'static',
      sortBy: 'name',
      groupSimilar: true,
      autoPlaySkipCensored: false,
    };
    expect(autoPlayGroup(told([0, 2], { settings }))?.paths).toEqual([
      'a.png',
      'b.png',
      'x.png',
    ]);
  });
});

// What autoplay may show next, to load it ahead: the next file of the group
// being played, and the next item of the list.
describe('the files autoplay loads ahead', () => {
  const playing = (more: Record<string, unknown> = {}, settings = {}) =>
    context({
      settings: {
        filters: 'static',
        sortBy: 'name',
        groupSimilar: true,
        autoPlay: true,
        ...settings,
      },
      ...more,
    });
  const ahead = (from: any) => autoPlayNext(from).map((file) => file.path);

  it('are the next of the group and the next item of the list', () => {
    // The list is a.png (with b.png behind it) and c.png.
    expect(ahead(playing())).toEqual(['b.png', 'c.png']);
  });

  it('go round: after the last of the group its first, after the last item the first', () => {
    const last = playing();
    last.similarView.shown = { path: 'x.png', mtimeMs: 0 };
    expect(ahead(last)).toEqual(['a.png', 'c.png']);
    expect(ahead(playing({ cursor: 1, similarView: null }))).toEqual(['a.png']);
  });

  it('leave out the censored versions autoplay skips', () => {
    const skipping = playing({
      similarSets: indexSimilarSets({
        runAt: 1,
        threshold: 98,
        sets: [['a.png', 'b.png']],
        censored: [[0, 2]],
      }),
    });
    expect(ahead(skipping)).toEqual(['x.png', 'c.png']);
  });

  it('are none without autoplay, with the option off, or in battle mode', () => {
    expect(ahead(playing({}, { autoPlay: false }))).toEqual([]);
    expect(ahead(playing({}, { autoPlayPrefetch: false }))).toEqual([]);
    expect(ahead(playing({}, { battleMode: true }))).toEqual([]);
  });

  it('are none in a list of one picture with nothing behind it', () => {
    const one = playing({
      libraryLoadId: 'alone',
      library: [{ path: 'c.png', mtimeMs: 3 }],
      similarView: null,
    });
    expect(ahead(one)).toEqual([]);
  });

  it('are the next item alone where nothing is played in its place', () => {
    // Without grouping the list is a.png, b.png, c.png.
    expect(ahead(playing({}, { groupSimilar: false }))).toEqual(['b.png']);
  });

  it('name no file twice, and not the one on screen', () => {
    // A look-alike from another set, which is the next item as well.
    const twice = playing();
    twice.similarView.paths = ['a.png', 'c.png'];
    expect(ahead(twice)).toEqual(['c.png']);
    // A list of one item: what comes after it is the item itself.
    const one = playing({
      libraryLoadId: 'one item',
      library: [
        { path: 'a.png', mtimeMs: 1 },
        { path: 'b.png', mtimeMs: 2 },
      ],
    });
    expect(ahead(one)).toEqual(['b.png']);
    one.similarView.shown = { path: 'b.png', mtimeMs: 0 };
    expect(ahead(one)).toEqual(['x.png', 'a.png']);
  });

  it('are the page after the two on screen in comic mode', () => {
    const pages = playing(
      { similarView: null },
      { groupSimilar: false, comicMode: true }
    );
    expect(ahead(pages)).toEqual(['c.png']);
    expect(ahead({ ...pages, cursor: 2 })).toEqual(['b.png']);
  });

  it('say where the video thumbnail of a listed item is taken', () => {
    const clips = playing(
      {
        libraryLoadId: 'clips',
        library: [
          { path: 'a.png', mtimeMs: 1 },
          { path: 'v.mp4', mtimeMs: 2, timeStamp: 7 },
        ],
        similarView: null,
        similarSets: null,
      },
      { filters: 'all' }
    );
    expect(autoPlayNext(clips)).toEqual([
      { path: 'v.mp4', mtimeMs: 2, timeStamp: 7 },
    ]);
  });
});
