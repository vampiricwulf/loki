// Unrun text in the search line, and what a click does to it.
import {
  clickTag,
  closeSuggestions,
  discardDraft,
  editLine,
  getDraft,
  moveCaret,
  queryFromLine,
  setLineContext,
  settleDraft,
  shownLine,
  takeSuggestion,
  withUnrunLine,
} from '../renderer/query/line-draft';
import { lineText } from '../renderer/query/line';
import type { Predicate, Query } from '../renderer/query/types';

const categories = [{ label: 'People' }, { label: 'Suggested' }];
const tags = ['smile', 'long hair', 'a', 'b', 'c', 'Anna Lee', 'dress'].map(
  (label) => ({ label })
);
const chip: Predicate = { type: 'visual', value: 'cats', exclude: false };
const q = (text: string, ...chips: Predicate[]): Query =>
  queryFromLine(text, { predicates: chips });
const type = (query: Query, text: string, caret = text.length) =>
  editLine(query, text, caret);

beforeEach(() => {
  discardDraft();
  setLineContext(categories, tags);
});

describe('the line on screen', () => {
  it('is the search, until something is typed', () => {
    const query = q('smile$ -dress');
    expect(shownLine(query)).toMatchObject({ text: 'smile$ -dress', dirty: false, open: false });
    type(query, 'smile$ lon');
    expect(shownLine(query)).toMatchObject({ text: 'smile$ lon', caret: 10, dirty: true, open: true });
  });

  it('is written from the predicates when the search has no text', () => {
    expect(shownLine({ predicates: [{ type: 'tag', value: 'long hair', exclude: false }] }).text).toBe(
      '"long hair$"'
    );
  });

  it('forgets unrun text when the search changes under it', () => {
    type(q('a$'), 'a$ lon');
    expect(shownLine(q('b$'))).toMatchObject({ text: 'b$', dirty: false });
  });

  it('comes back when its search is cancelled, and not after it has landed', () => {
    const before = q('a$');
    type(before, 'a$ b$');
    const ran = queryFromLine('a$ b$', before);
    expect(shownLine(ran).dirty).toBe(false);
    settleDraft(before); // cancelled: back on the old results
    expect(shownLine(before)).toMatchObject({ text: 'a$ b$', dirty: true });
    settleDraft(ran); // landed
    expect(getDraft()).toBeNull();
    expect(shownLine(before).text).toBe('a$');
  });

  it('keeps what was typed while a search was running', () => {
    const running = q('a$');
    type(running, 'a$ lon');
    settleDraft(running);
    expect(shownLine(running).text).toBe('a$ lon');
  });

  it('closing the suggestions keeps the text', () => {
    const query = q('');
    type(query, 'lon');
    closeSuggestions();
    expect(shownLine(query)).toMatchObject({ text: 'lon', dirty: true, open: false });
    moveCaret(query, 1);
    expect(shownLine(query)).toMatchObject({ caret: 1, open: false });
  });
});

describe('queryFromLine', () => {
  it('keeps the similarity chips', () => {
    expect(q('smile$', chip).predicates).toEqual([
      { type: 'tag', value: 'smile', exclude: false },
      chip,
    ]);
    expect(q('', chip)).toEqual({ predicates: [chip], text: '' });
  });
});

describe('clicking a tag', () => {
  const click = (query: Query, label: string, mode: string) => lineText(clickTag(query, label, mode));

  it.each([
    ['', 'AND', 'b$'],
    ['a$', 'AND', 'a$ b$'],
    ['a$ b$', 'AND', 'a$'],
    ['~b$ a$', 'AND', 'a$'],
    ['a$', 'OR', '~a$ ~b$'],
    ['a$ smile -dress', 'OR', '~a$ smile -dress ~b$'],
    ['~a$ c$', 'OR', '~a$ c$ ~b$'],
    ['faces:ungrouped', 'OR', '~faces:ungrouped ~b$'],
    ['a$ smile', 'EXCLUSIVE', 'b$'],
    ['a$ b$', 'EXCLUSIVE', ''],
  ])('%j in %s mode gives %j', (line, mode, expected) => {
    expect(click(q(line), 'b', mode)).toBe(expected);
  });

  it('keeps other unrun text and runs it too', () => {
    const query = q('a$');
    type(query, 'a$ dress$');
    expect(click(query, 'b', 'AND')).toBe('a$ dress$ b$');
  });

  it('runs a tag that was typed but not run, instead of removing it', () => {
    const query = q('');
    type(query, 'b$');
    expect(click(query, 'b', 'AND')).toBe('b$');
    expect(click(query, 'b', 'EXCLUSIVE')).toBe('b$');
  });

  it('does not remove it before the tags have loaded either', () => {
    setLineContext(undefined, undefined);
    const query = q('');
    type(query, 'long_hair$');
    expect(clickTag(query, 'long hair', 'AND').predicates).toHaveLength(1);
  });

  it.each([
    ['a$ lon', 'AND', 'a$ "long hair$"'],
    ['a$ lon', 'EXCLUSIVE', 'a$ "long hair$"'],
    ['a$ -lon', 'AND', 'a$ -"long hair$"'],
    ['a$ long ha', 'AND', 'a$ "long hair$"'],
    ['a$ "long ha', 'AND', 'a$ "long hair$"'],
  ])('finishes a half-typed term: %j in %s mode', (text, mode, expected) => {
    const query = q('a$');
    type(query, text);
    expect(click(query, 'long hair', mode)).toBe(expected);
  });

  it('does not replace a finished term the caret happens to be in', () => {
    const query = q('smile');
    type(query, 'smile dress$', 2);
    expect(click(query, 'b', 'AND')).toBe('smile dress$ b$');
  });

  it('does not finish a category with a tag', () => {
    const query = q('');
    type(query, 'in:peo');
    expect(click(query, 'b', 'AND')).toBe('in:peo b$');
  });

  it('keeps the chips', () => {
    expect(clickTag(q('a$', chip), 'b', 'AND').predicates).toContainEqual(chip);
  });
});

describe('taking a suggestion', () => {
  const tagItem = (value: string) => ({ type: 'tag', value, exclude: false } as Predicate);

  it.each([
    ['-smi', 'smile', undefined, '-smile$ '],
    ['a$ ~lon', 'long hair', undefined, 'a$ ~"long hair$" '],
    ['people:an', 'Anna Lee', undefined, 'people:"Anna Lee$" '],
    ['a$ long ha', 'long hair', 3, 'a$ "long hair$" '],
  ])('%j', (text, label, start, expected) => {
    const query = q('');
    type(query, text);
    takeSuggestion(query, tagItem(label), start);
    expect(shownLine(query)).toMatchObject({ text: expected, caret: expected.length, open: false });
  });

  it('replaces only the term at the caret when the row was listed for another', () => {
    const query = q('');
    type(query, 'long ha -smile lo');
    takeSuggestion(query, tagItem('long hair'), 0);
    expect(shownLine(query).text).toBe('long ha -smile "long hair$" ');

    // Plain words all the way, so the old start is a possible one here too.
    const plain = q('');
    type(plain, 'long ha smile');
    takeSuggestion(plain, tagItem('long hair'), 0);
    expect(shownLine(plain).text).toBe('long ha "long hair$" ');
  });

  it('finishes a category', () => {
    const query = q('');
    type(query, '~in:peo');
    takeSuggestion(query, { type: 'category', value: 'People', exclude: false });
    expect(shownLine(query).text).toBe('~in:people ');
  });

  it('does nothing when nothing is being typed there', () => {
    const query = q('');
    type(query, 'smile ');
    takeSuggestion(query, tagItem('dress'));
    expect(shownLine(query).text).toBe('smile ');
  });
});

it('a search added from elsewhere takes unrun text with it', () => {
  const query = q('a$', chip);
  type(query, 'a$ dress$');
  expect(withUnrunLine(query)).toEqual(q('a$ dress$', chip));
  discardDraft();
  expect(withUnrunLine(query)).toBe(query);
});
