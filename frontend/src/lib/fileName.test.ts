import { describe, expect, it } from 'vitest';
import vectors from '../../../testdata/sanitize_vectors.json';
import { sanitizeFileName } from './fileName';

describe('sanitizeFileName', () => {
    it.each(vectors.cases.map(c => [c.name, c] as const))('matches the server: %s', (_, c) => {
        expect(sanitizeFileName(c.input)).toBe(c.expected);
    });

    it('replaces a lone surrogate and keeps the zero width joiner', () => {
        expect(sanitizeFileName('a\ud800b')).toBe('a\ufffdb');
        expect(sanitizeFileName('a\u200db')).toBe('a\u200db');
    });

    it('removes trailing dots and white space and falls back to "file"', () => {
        expect(sanitizeFileName(' report. . ')).toBe('report');
        expect(sanitizeFileName('\u0000\u202e')).toBe('file');
    });
});
