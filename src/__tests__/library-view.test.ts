import fs from 'fs';
import path from 'path';
import { currentItem, libraryView } from '../renderer/library-view';

const ROOT = path.join(__dirname, '..', 'renderer');

function sources(dir: string): string[] {
  return fs.readdirSync(dir, { withFileTypes: true }).flatMap((e) => {
    const p = path.join(dir, e.name);
    if (e.isDirectory()) return sources(p);
    return /\.tsx?$/.test(e.name) ? [p] : [];
  });
}

describe('library view', () => {
  test('is the only caller of filter()', () => {
    const callers = sources(ROOT).filter((p) =>
      /import filter\b[^;]*from '[^']*\/filter'/.test(fs.readFileSync(p, 'utf8'))
    );
    expect(callers.map((p) => path.relative(ROOT, p))).toEqual([
      'library-view.ts',
    ]);
  });

  test('lists and finds the current item in view order', () => {
    const context: any = {
      libraryLoadId: 'view',
      textFilter: '',
      library: [
        { path: 'b.png', mtimeMs: 1 },
        { path: 'clip.mp4', mtimeMs: 3 },
        { path: 'a.png', mtimeMs: 2 },
      ],
      settings: { filters: 'static', sortBy: 'name' },
      cursor: 1,
    };
    expect(libraryView(context).map((i) => i.path)).toEqual(['a.png', 'b.png']);
    expect(currentItem(context)?.path).toBe('b.png');
    expect(currentItem({ ...context, cursor: 9 })).toBeUndefined();
  });
});
