import {
  exactTerm,
  lineFromPredicates,
  parseLine,
  replaceTerm,
  termAt,
  tagLabelIndex,
  type LineContext,
} from '../renderer/query/line';
import type { Predicate } from '../renderer/query/types';

const ctx: LineContext = {
  categories: ['People', 'Suggested', 'Character', 'My Stuff'],
  labels: tagLabelIndex([
    'smile', 'long hair', 'o_o', ':3', '2b (nier:automata)', '夏　海', 'a\u00a0b', 'Anna Lee',
    'a"b', 'cash$', '100%', '-x', '~x', 'Twin', 'twin', 'a', '9s', '2b', 'comic',
  ]),
};
const parse = (text: string) =>
  parseLine(text, ctx).terms.map(({ predicate: { exclude, ...rest } }) =>
    exclude ? { ...rest, exclude } : rest
  );
const term = (value: string, extra = {}) => ({ type: 'term', value, ...extra });
const tag = (value: string, extra = {}) => ({ type: 'tag', value, ...extra });

describe('parseLine', () => {
  it.each<[string, unknown[]]>([
    ['smile', [term('smile')]],
    ['smile comic', [term('smile'), term('comic')]],
    ['smile, comic,', [term('smile'), term('comic')]],
    ['"long hair"', [term('long hair')]],
    ['long_hair', [term('long_hair')]],
    ['"long\thair$"', [tag('long hair')]],
    // Names really are written with these; a tab is only ever pasted.
    ['"long\u00a0hair"', [term('long\u00a0hair')]],
    ['title:"\u590f\u3000\u6d77"', [{ type: 'title', value: '\u590f\u3000\u6d77' }]],
    ['path:"a\tb"', [{ type: 'path', value: 'a\tb' }]],
    ['smil*', [term('smil')]],
    ['smil%', [term('smil')]],
    // Asking for a wildcard: not E-Hentai's exact two-letter tag.
    ['ex*', [term('ex')]],
    ['-2b%', [term('2b', { exclude: true })]],
    ['e*', [tag('e', { unresolved: true })]],
    ['smile$', [tag('smile')]],
    ['-comic', [term('comic', { exclude: true })]],
    ['-"long hair"', [term('long hair', { exclude: true })]],
    ['-people:anna', [{ type: 'tagword', value: 'anna', namespace: 'People', exclude: true }]],
    ['~smile ~comic', [term('smile', { any: true }), term('comic', { any: true })]],
    ['-~smile', [term('smile', { exclude: true })]],
    ['~-smile', [term('smile', { exclude: true })]],
    ['people:anna', [{ type: 'tagword', value: 'anna', namespace: 'People' }]],
    ['PEOPLE:anna', [{ type: 'tagword', value: 'anna', namespace: 'People' }]],
    ['my_stuff:anna', [{ type: 'tagword', value: 'anna', namespace: 'My Stuff' }]],
    ['c:sakura$', [tag('sakura', { namespace: 'Character', unresolved: true })]],
    ['char:sakura', [{ type: 'tagword', value: 'sakura', namespace: 'Character' }]],
    ['tag:smile', [{ type: 'tagword', value: 'smile' }]],
    ['title:berry', [{ type: 'title', value: 'berry' }]],
    ['title:"comic aun"', [{ type: 'title', value: 'comic aun' }]],
    ['comment:text', [{ type: 'description', value: 'text' }]],
    ['description:text', [{ type: 'description', value: 'text' }]],
    ['path:"D:\\a b\\"', [{ type: 'path', value: 'D:\\a b\\' }]],
    ['path:100%', [{ type: 'path', value: '100%' }]],
    ['hash:abc', [{ type: 'hash', value: 'abc' }]],
    ['in:people', [{ type: 'category', value: 'People' }]],
    ['orientation:Portrait', [{ type: 'orientation', value: 'portrait' }]],
    ['faces:ungrouped', [{ type: 'faces', value: 'ungrouped' }]],
    ['dupe:12', [{ type: 'dupe', value: '12' }]],
    ['#smile', [tag('smile')]],
  ])('%s', (text, expected) => {
    expect(parse(text)).toEqual(expected);
  });

  describe('exact terms', () => {
    it.each<[string, unknown]>([
      ['"long hair$"', tag('long hair')],
      ['"long hair"$', tag('long hair')],
      ['long_hair$', tag('long hair')],
      ['LONG_HAIR$', tag('long hair')],
      ['o_o$', tag('o_o')],
      ['people:"anna lee$"', tag('Anna Lee', { namespace: 'People' })],
      ['people:anna_lee$', tag('Anna Lee', { namespace: 'People' })],
      ['twin$', tag('twin')],
      ['Twin$', tag('Twin')],
      ['TWIN$', tag('TWIN', { unresolved: true })],
      ['nosuch$', tag('nosuch', { unresolved: true })],
    ])('%s', (text, expected) => {
      expect(parse(text)).toEqual([expected]);
    });

    it('is never an active tag when the tag list is not known', () => {
      const { terms } = parseLine('smile$', { categories: [] });
      expect(terms[0].predicate.unresolved).toBe(true);
    });
  });

  it('only splits on a colon after a name it knows', () => {
    expect(parse('2b_(nier:automata)')).toEqual([term('2b_(nier:automata)')]);
    expect(parse('foo:bar')).toEqual([term('foo:bar')]);
    expect(parse('g:bar')).toEqual([term('g:bar')]); // no Group category here
    expect(parse('"people:anna"')).toEqual([term('people:anna')]);
  });

  describe('short words, with the wiki’s own examples', () => {
    it.each<[string, unknown[]]>([
      ['a dick in a box', [term('a dick'), term('in a box')]],
      ['novel ai', [term('novel ai')]],
      ['ex on the ox', [term('ex on the ox')]],
      ['big breasts', [term('big breasts')]],
      ['blue small dress', [term('blue'), term('small dress')]],
      ['9s people:a 2b', [tag('9s'), tag('a', { namespace: 'People' }), tag('2b')]],
      [':3', [tag(':3')]],
      ['-ai', [tag('ai', { unresolved: true, exclude: true })]],
      ['"ai"', [term('ai')]],
      ['"big" dress', [term('big'), term('dress')]],
      ['千歌', [term('千歌')]],
    ])('%s', (text, expected) => {
      expect(parse(text)).toEqual(expected);
    });

    it('says what was searched instead', () => {
      expect(parseLine('big dress smile', ctx).notices).toEqual([
        'Searched as "big dress" smile',
      ]);
      expect(parseLine('smile comic', ctx).notices).toEqual([]);
    });
  });

  it.each(['', '   ', ',', '-', '~', '$', '""', '-""', '~$', '*', '"', 'people:', 'people:$', 'title:""'])(
    'drops the empty term in %j',
    (text) => {
      expect(parse(text)).toEqual([]);
    }
  );

  it('runs an unclosed quote to the end of the line', () => {
    expect(parse('smile "long ha')).toEqual([term('smile'), term('long ha')]);
  });

  it('reads a pasted line', () => {
    expect(parse('smile\t\ncomic\u00a0“long hair”')).toEqual([
      term('smile'), term('comic'), term('long hair'),
    ]);
  });

  it('reads curly quotes inside straight ones as part of the name', () => {
    expect(parse('"say “hi”$" smile$')).toEqual([
      { type: 'tag', value: 'say “hi”', unresolved: true },
      { type: 'tag', value: 'smile' },
    ]);
  });

  it('keeps one of a repeated term', () => {
    expect(parse('smile smile -smile')).toEqual([
      term('smile'), term('smile', { exclude: true }),
    ]);
  });
});

describe('writing terms', () => {
  it.each(['smile', 'long hair', 'o_o', ':3', '2b (nier:automata)', 'a"b', 'cash$', '100%', '-x', '~x', 'a', 'Anna Lee', '夏　海', 'a\u00a0b'])(
    'exactTerm(%j) reads back as that tag',
    (label) => {
      expect(parse(exactTerm(label))).toEqual([tag(label)]);
      expect(parse(exactTerm(label, { exclude: true }))).toEqual([tag(label, { exclude: true })]);
      expect(parse(exactTerm(label, { any: true, namespace: 'My Stuff' }))).toEqual([
        tag(label, { any: true, namespace: 'My Stuff' }),
      ]);
    }
  );

  it('keeps simple tags readable', () => {
    expect(exactTerm('smile')).toBe('smile$');
    expect(exactTerm('long hair')).toBe('"long hair$"');
    expect(exactTerm('anna lee', { namespace: 'People' })).toBe('people:"anna lee$"');
  });

  it.each([
    'smile "long hair" -comic ~long_hair ~smile$ people:anna -tag:smile',
    'title:"a b" path:"D:\\a b\\" comment:"say ""hi""" hash:abc in:people orientation:portrait faces:ungrouped dupe:12',
    '"ai" "cash$$" "100%" ":3" "a:b" "big"',
    'people:"Anna Lee$" "my stuff":x-ray',
  ])('%s survives being written back', (text) => {
    const { terms } = parseLine(text, ctx);
    const line = lineFromPredicates(terms.map((t) => t.predicate));
    expect(parse(line)).toEqual(parse(text));
    expect(line).toBe(text);
  });

  it('leaves similarity chips out of the line', () => {
    const chip: Predicate = { type: 'visual', value: 'cats', exclude: false };
    expect(lineFromPredicates([chip, { type: 'term', value: 'smile', exclude: false }])).toBe('smile');
  });
});

describe('termAt', () => {
  const at = (marked: string) => {
    const caret = marked.indexOf('|');
    return termAt(marked.replace('|', ''), caret, ctx);
  };
  it('finds the term being typed and what surrounds it', () => {
    expect(at('foo smi|')).toMatchObject({ start: 4, end: 7, word: 'smi' });
    expect(at('foo sm|i bar')).toMatchObject({ start: 4, end: 7, word: 'smi' });
    expect(at('foo -smi|')).toMatchObject({ word: 'smi', exclude: true });
    expect(at('~smi|')).toMatchObject({ word: 'smi', any: true });
    expect(at('people:an|')).toMatchObject({ word: 'an', namespace: 'People' });
    expect(at('-people:"anna l|')).toMatchObject({ start: 0, word: 'anna l', namespace: 'People', exclude: true });
    expect(at('"long ha|')).toMatchObject({ start: 0, end: 8, word: 'long ha' });
    expect(at('smile$|')).toMatchObject({ word: 'smile' });
  });
  it('is nothing between terms, or where no tag belongs', () => {
    expect(at('foo |')).toBeNull();
    expect(at('|')).toBeNull();
    expect(at('-|')).toBeNull();
    expect(at('path:D|')).toBeNull();
    expect(at('title:x|')).toBeNull();
  });
  it('knows the values of in: and orientation:, from the first letter on', () => {
    expect(at('foo -in:peo|')).toMatchObject({ start: 4, end: 11, word: 'peo', field: 'category', exclude: true });
    expect(at('in:|')).toMatchObject({ word: '', field: 'category' });
    expect(at('orientation:|')).toMatchObject({ word: '', field: 'orientation' });
  });
  it('offers the unquoted words before it as one phrase', () => {
    expect(at('-comic very long ha|')?.phrases).toEqual([
      { start: 7, word: 'very long ha' },
      { start: 12, word: 'long ha' },
    ]);
    expect(at('"x" ha|')?.phrases).toEqual([]);
    expect(at('long -ha|')?.phrases).toEqual([]);
  });
});

describe('replaceTerm', () => {
  it('replaces only that term and leaves the caret ready for the next', () => {
    expect(replaceTerm('foo smi bar', { start: 4, end: 7 }, 'smile$')).toEqual({ text: 'foo smile$ bar', caret: 11 });
    expect(replaceTerm('foo smi', { start: 4, end: 7 }, 'smile$')).toEqual({ text: 'foo smile$ ', caret: 11 });
  });
});
