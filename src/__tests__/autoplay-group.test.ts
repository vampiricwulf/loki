import { autoPlayGroup } from '../renderer/autoplay-group';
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
