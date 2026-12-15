import { describe, expect, it } from 'vitest';
import vectors from '../../../testdata/lang_match_vectors.json';
import { isLanguage } from './languages';
import { matchLanguage, matchTag } from './match';

describe('matchLanguage', () => {
    it('agrees with testdata/lang_match_vectors.json', () => {
        expect(vectors.length).toBeGreaterThan(0);
        for (const v of vectors) {
            expect(matchLanguage(v.tags), JSON.stringify(v.tags)).toBe(v.want);
            if (v.want !== null) {
                expect(isLanguage(v.want), v.want).toBe(true);
            }
        }
    });

    it('selects nothing for an inherited object property name', () => {
        expect(matchTag('constructor')).toBeNull();
        expect(matchTag('__proto__')).toBeNull();
    });
});
