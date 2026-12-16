import { describe, expect, it } from 'vitest';
import { MAX_LOGO_BYTES, logoProblem } from './logo';

describe('logoProblem', () => {
    it('accepts PNG and WebP up to 512 KiB', () => {
        expect(logoProblem({ type: 'image/png', size: MAX_LOGO_BYTES })).toBeNull();
        expect(logoProblem({ type: 'image/webp', size: 1 })).toBeNull();
        expect(logoProblem({ type: 'image/png', size: MAX_LOGO_BYTES + 1 })).toBe('size');
        expect(logoProblem({ type: 'image/svg+xml', size: 10 })).toBe('type');
        expect(logoProblem({ type: '', size: 10 })).toBe('type');
    });
});
