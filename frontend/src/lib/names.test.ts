import { describe, expect, it } from 'vitest';
import { MAX_DISPLAY_NAME, splitEmails, validDisplayName } from './names';

describe('validDisplayName', () => {
    it('accepts 1 to 100 characters after trimming', () => {
        expect(validDisplayName('a')).toBe(true);
        expect(validDisplayName('  Hanako  ')).toBe(true);
        expect(validDisplayName('x'.repeat(MAX_DISPLAY_NAME))).toBe(true);
    });

    it('refuses an empty or a too long name', () => {
        expect(validDisplayName('')).toBe(false);
        expect(validDisplayName('   ')).toBe(false);
        expect(validDisplayName('x'.repeat(MAX_DISPLAY_NAME + 1))).toBe(false);
    });
});

describe('splitEmails', () => {
    it('splits on line breaks, commas and spaces and drops repeats', () => {
        expect(splitEmails('a@example.com\nb@example.com, c@example.com  a@example.com')).toEqual([
            'a@example.com',
            'b@example.com',
            'c@example.com',
        ]);
    });

    it('returns nothing for blank text', () => {
        expect(splitEmails(' \n , ')).toEqual([]);
    });
});
