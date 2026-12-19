import { expect, test } from 'vitest';
import { generatePassword } from './generatePassword';
import { passwordProblem } from './linkPassword';

const typed = (password: string) => ({ on: true, password });

test('a password has 8 to 256 characters', () => {
    expect(passwordProblem(typed('1234567'), false)).toBe('tooShort');
    expect(passwordProblem(typed('12345678'), false)).toBeNull();
    expect(passwordProblem(typed('a'.repeat(256)), false)).toBeNull();
    expect(passwordProblem(typed('a'.repeat(257)), false)).toBe('tooLong');
    expect(passwordProblem(typed(generatePassword()), false)).toBeNull();
});

test('characters are counted in the NFKC form', () => {
    // Eight code points that compose to four, and one ligature of two letters.
    expect(passwordProblem(typed('e\u0301'.repeat(4)), false)).toBe('tooShort');
    expect(passwordProblem(typed(`123456\uFB01`), false)).toBeNull();
    expect(passwordProblem(typed('\u{1F600}'.repeat(7)), false)).toBe('tooShort');
});

test('an empty password is a problem unless the link has one to keep', () => {
    expect(passwordProblem(typed(''), false)).toBe('empty');
    expect(passwordProblem(typed(''), true)).toBeNull();
    expect(passwordProblem({ on: false, password: 'short' }, false)).toBeNull();
});
