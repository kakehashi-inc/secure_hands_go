/**
 * Returns the six digits of a confirmation code as a person types it: NFKC
 * (full-width digits become ASCII digits), without spaces and hyphens; null
 * when the rest is not six digits.
 */
export function emailCodeDigits(value: string): string | null {
    const digits = value.normalize('NFKC').replace(/[\s-]/g, '');
    return /^[0-9]{6}$/.test(digits) ? digits : null;
}
