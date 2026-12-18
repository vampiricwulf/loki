// The LINE mode (the search line) is built twice: here and in
// media-server/media_query.go. The Go tests run the shared cases on a real
// database and record the statements; this holds the desktop builder to them.
import fs from 'fs';
import path from 'path';
import { buildMediaQuery } from '../main/query-sql';
import type { Predicate } from '../renderer/query/types';

const read = (name: string) =>
  JSON.parse(
    fs.readFileSync(
      path.join(__dirname, '../../media-server/testdata', name),
      'utf8'
    )
  );

const { cases } = read('line-search.json');
const recorded: { name: string; sql: string; params: string[] }[] = read(
  'line-search-sql.json'
);
const norm = (s: string) => s.replace(/\s+/g, ' ').trim();

describe('buildMediaQuery LINE mode', () => {
  it('covers every recorded case', () => {
    expect(recorded.map((r) => r.name)).toEqual(
      cases.map((c: { name: string }) => c.name)
    );
  });

  cases.forEach((c: { name: string; predicates: Predicate[] }, i: number) => {
    it(c.name, () => {
      const { sql, params } = buildMediaQuery(c.predicates, 'LINE');
      expect(norm(sql)).toBe(norm(recorded[i].sql));
      expect(params).toEqual(recorded[i].params);
    });
  });

  it('reads exact tags alone exactly as an intersection does', () => {
    const preds: Predicate[] = [
      { type: 'tag', value: 'a', exclude: false },
      { type: 'tag', value: 'b', exclude: false },
      { type: 'tag', value: 'c', exclude: true },
    ];
    expect(buildMediaQuery(preds, 'LINE')).toEqual(buildMediaQuery(preds, 'AND'));
  });
});
