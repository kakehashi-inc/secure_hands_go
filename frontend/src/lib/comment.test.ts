import { describe, expect, it } from 'vitest';
import { commentFits, commentLength, MAX_COMMENT, normalizeComment } from './comment';

describe('normalizeComment', () => {
    it('keeps line feeds and turns CRLF and CR into them', () => {
        expect(normalizeComment('a\r\nb\rc\nd')).toBe('a\nb\nc\nd');
    });

    it('removes control and bidirectional characters', () => {
        const tab = String.fromCodePoint(9);
        const nul = String.fromCodePoint(0);
        const c1 = String.fromCodePoint(0x85);
        const rlo = String.fromCodePoint(0x202e);
        const lri = String.fromCodePoint(0x2066);
        expect(normalizeComment(`a${tab}b${nul}c${c1}d${rlo}e${lri}f`)).toBe('abcdef');
    });

    it('composes to NFC', () => {
        expect(normalizeComment(`e${String.fromCodePoint(0x301)}`)).toBe(String.fromCodePoint(0xe9));
    });
});

describe('commentLength', () => {
    it('counts code points of the stored form', () => {
        const smile = String.fromCodePoint(0x1f600);
        expect(commentLength(smile)).toBe(1);
        expect(commentLength('a\r\nb')).toBe(3);
        expect(commentFits('x'.repeat(MAX_COMMENT))).toBe(true);
        expect(commentFits('x'.repeat(MAX_COMMENT + 1))).toBe(false);
    });
});
