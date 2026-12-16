import { describe, expect, it } from 'vitest';
import { emailCodeDigits } from './emailCode';

describe('confirmation codes', () => {
    it('reads six digits as they are typed', () => {
        expect(emailCodeDigits('123456')).toBe('123456');
        expect(emailCodeDigits(' 123 456 ')).toBe('123456');
        expect(emailCodeDigits('123-456')).toBe('123456');
        expect(emailCodeDigits('１２３４５６')).toBe('123456');
        expect(emailCodeDigits('１２３－４５６')).toBe('123456');
        expect(emailCodeDigits('１２３　４５６')).toBe('123456');
    });

    it('refuses anything else', () => {
        expect(emailCodeDigits('')).toBeNull();
        expect(emailCodeDigits('12345')).toBeNull();
        expect(emailCodeDigits('1234567')).toBeNull();
        expect(emailCodeDigits('12a456')).toBeNull();
        expect(emailCodeDigits('١٢٣٤٥٦')).toBeNull();
    });
});
