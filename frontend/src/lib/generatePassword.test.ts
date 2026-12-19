import { afterEach, describe, expect, it, vi } from 'vitest';
import { generatePassword } from './generatePassword';

describe('generatePassword', () => {
    afterEach(() => vi.restoreAllMocks());

    it('makes 16 letters and digits that do not look alike, different each time', () => {
        const made = Array.from({ length: 200 }, generatePassword);
        for (const p of made) {
            expect(p).toMatch(/^[A-HJ-NP-Za-km-z2-9]{16}$/);
        }
        expect(new Set(made).size).toBe(made.length);
    });

    it('draws again for the bytes that would favor some characters', () => {
        const draws = [new Array<number>(16).fill(255), new Array<number>(16).fill(0)];
        vi.spyOn(crypto, 'getRandomValues').mockImplementation(array => {
            (array as Uint8Array).set(draws.shift() ?? []);
            return array;
        });
        expect(generatePassword()).toBe('A'.repeat(16));
    });
});
