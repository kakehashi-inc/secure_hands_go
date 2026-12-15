import { describe, expect, it } from 'vitest';
import { ApiError } from '../api/client';
import { collectDropped } from './drop';
import { PasteNamer, isBrowserImageName, pastedImageExtension } from './names';
import { PENDING_KEY, pendingStore } from './pending';
import { classifyFailure, retryDelayMs } from './retry';

/** A Storage held in memory. */
function memoryStorage(): Storage {
    const map = new Map<string, string>();
    return {
        get length() {
            return map.size;
        },
        clear: () => map.clear(),
        getItem: k => map.get(k) ?? null,
        key: i => [...map.keys()][i] ?? null,
        removeItem: k => void map.delete(k),
        setItem: (k, v) => void map.set(k, v),
    };
}

describe('retry', () => {
    it('waits 1, 2, 4, 8 and 16 seconds within 20%', () => {
        expect([1, 2, 3, 4, 5].map(a => retryDelayMs(a, null, () => 0.5))).toEqual([1000, 2000, 4000, 8000, 16000]);
        expect(retryDelayMs(1, null, () => 0)).toBe(800);
        expect(retryDelayMs(5, null, () => 0.999999)).toBe(19200);
    });

    it('follows Retry-After up to 60 seconds', () => {
        expect(retryDelayMs(1, 7, () => 0.5)).toBe(7000);
        expect(retryDelayMs(1, 600, () => 0.5)).toBe(60000);
    });

    it('sorts failures', () => {
        const api = (status: number, code: string, params = {}) => new ApiError(status, code, params);
        expect(classifyFailure(new ApiError(0, 'network'))).toBe('retry');
        expect(classifyFailure(new DOMException('t', 'TimeoutError'))).toBe('retry');
        expect(classifyFailure(new DOMException('r', 'NotReadableError'))).toBe('unreadable');
        for (const s of [408, 429, 500, 502, 503, 504]) {
            expect(classifyFailure(api(s, 'x'))).toBe('retry');
        }
        expect(classifyFailure(api(409, 'state_conflict', { reason: 'chunk_in_progress' }))).toBe('retry');
        expect(classifyFailure(api(409, 'state_conflict', { reason: 'chunk_conflict' }))).toBe('fatal');
        expect(classifyFailure(api(409, 'state_conflict', { reason: 'upload_finalizing' }))).toBe('finalizing');
        expect(classifyFailure(api(409, 'upload_incomplete', { missing_chunks: 2 }))).toBe('incomplete');
        expect(classifyFailure(api(404, 'upload_not_found'))).toBe('gone');
        expect(classifyFailure(api(410, 'upload_expired'))).toBe('gone');
        expect(classifyFailure(api(403, 'upload_revoked'))).toBe('gone');
        expect(classifyFailure(api(429, 'concurrency_limited', { kind: 'uploads' }))).toBe('limited');
        expect(classifyFailure(api(413, 'bad_response'))).toBe('proxyTooLarge');
        expect(classifyFailure(api(413, 'payload_too_large'))).toBe('fatal');
        expect(classifyFailure(api(400, 'validation_failed'))).toBe('fatal');
        expect(classifyFailure(api(507, 'insufficient_storage'))).toBe('fatal');
    });
});

describe('pending', () => {
    it('records each session once and removes the key when empty', () => {
        const storage = memoryStorage();
        const p = pendingStore(storage);
        p.add('a');
        p.add('b');
        p.add('a');
        expect(p.list()).toEqual(['a', 'b']);
        p.remove('a');
        expect(JSON.parse(storage.getItem(PENDING_KEY) ?? '')).toEqual(['b']);
        p.clear();
        expect(storage.getItem(PENDING_KEY)).toBeNull();
    });

    it('ignores a broken record and works without storage', () => {
        const storage = memoryStorage();
        storage.setItem(PENDING_KEY, '{');
        expect(pendingStore(storage).list()).toEqual([]);
        const none = pendingStore(null);
        none.add('a');
        expect(none.list()).toEqual([]);
    });
});

describe('names', () => {
    it('numbers names of the same second', () => {
        const n = new PasteNamer();
        expect(n.name('pasted-text', '20261215-120000', 'txt')).toBe('pasted-text-20261215-120000.txt');
        expect(n.name('pasted-image', '20261215-120000', 'png')).toBe('pasted-image-20261215-120000-2.png');
        expect(n.name('pasted-text', '20261215-120000', 'txt')).toBe('pasted-text-20261215-120000-3.txt');
        expect(n.name('pasted-text', '20261215-120001', 'txt')).toBe('pasted-text-20261215-120001.txt');
    });

    it('knows the image names and types of the clipboard', () => {
        expect(isBrowserImageName('image.png')).toBe(true);
        expect(isBrowserImageName('holiday.png')).toBe(false);
        expect(pastedImageExtension('image/jpeg')).toBe('jpg');
        expect(pastedImageExtension('image/tiff')).toBe('bin');
    });
});

describe('collectDropped', () => {
    it('leaves out folders and items that are not files', () => {
        const file = (name: string) => new File(['x'], name);
        const items = [
            { kind: 'file', getAsFile: () => file('a.txt'), webkitGetAsEntry: () => ({ isDirectory: false }) },
            { kind: 'file', getAsFile: () => file('folder'), webkitGetAsEntry: () => ({ isDirectory: true }) },
            { kind: 'string', getAsFile: () => null },
            { kind: 'file', getAsFile: () => file('b.txt'), webkitGetAsEntry: () => null },
        ];
        const out = collectDropped(items);
        expect(out.files.map(f => f.name)).toEqual(['a.txt', 'b.txt']);
        expect(out.folders).toBe(1);
    });
});
