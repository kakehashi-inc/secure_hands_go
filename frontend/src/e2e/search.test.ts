import { describe, expect, it } from 'vitest';
import { foldName, indexQuery, nameMatches, queryWords } from './search';

describe('e2e name search', () => {
    it('folds names with NFKC and lower case', () => {
        expect(foldName('\uFF21\uFF22c')).toBe('abc');
        expect(foldName('Report.PDF')).toBe('report.pdf');
    });

    it('takes at most five words of the keyword', () => {
        expect(queryWords('  a  B c d e f ')).toEqual(['a', 'b', 'c', 'd', 'e']);
        expect(queryWords('   ')).toEqual([]);
    });

    it('matches when every word is a part of the name', () => {
        expect(nameMatches('Quarterly Report 2026.pdf', queryWords('report 2026'))).toBe(true);
        expect(nameMatches('Quarterly Report 2026.pdf', queryWords('report 2025'))).toBe(false);
        expect(nameMatches('anything', [])).toBe(true);
    });

    it('drops the paging and keyword fields from the index query', () => {
        expect(indexQuery('q=x&cursor=c&limit=5&with_total=true&sort=name&type=image')).toEqual({
            sort: 'name',
            type: 'image',
        });
    });
});
