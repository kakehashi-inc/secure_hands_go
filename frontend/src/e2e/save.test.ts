import { describe, expect, it, vi } from 'vitest';
import { sizeMatches } from './save';

// The worker module reads the window when it loads; these tests do not save.
vi.mock('../sw/downloadWorker', () => ({ registerDownloadWorker: async () => null, saveThroughWorker: async () => {} }));

describe('sizeMatches', () => {
    it('accepts the ciphertext size of the stated plaintext size', () => {
        expect(sizeMatches({ plainSize: 0, cipherSize: 16 })).toBe(true);
        expect(sizeMatches({ plainSize: 65_536, cipherSize: 65_552 })).toBe(true);
        expect(sizeMatches({ plainSize: 65_537, cipherSize: 65_569 })).toBe(true);
    });

    it('rejects a stated size that does not give the ciphertext size', () => {
        expect(sizeMatches({ plainSize: 10, cipherSize: 65_569 })).toBe(false);
        expect(sizeMatches({ plainSize: 65_537, cipherSize: 65_552 })).toBe(false);
        expect(sizeMatches({ plainSize: -1, cipherSize: 15 })).toBe(false);
        expect(sizeMatches({ plainSize: 1.5, cipherSize: 17.5 })).toBe(false);
    });
});
