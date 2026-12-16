import { describe, expect, it } from 'vitest';
import { tokenFromHash } from './passwordReset';

describe('password reset links', () => {
    it('reads the token of the fragment', () => {
        expect(tokenFromHash('#token=shp_abc-DEF_123')).toBe('shp_abc-DEF_123');
        expect(tokenFromHash('token=x')).toBe('x');
        expect(tokenFromHash('#token=')).toBeNull();
        expect(tokenFromHash('')).toBeNull();
    });
});
