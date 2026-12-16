import { describe, expect, it } from 'vitest';
import { newFileKey } from '../crypto/envelope';
import { keepUploaderKey, linkHash, pruneUploaderKeys, uploaderKey, type UploaderKeyStore } from './uploaderKeys';

function memoryStore(): UploaderKeyStore & { entries: Map<string, CryptoKey> } {
    const entries = new Map<string, CryptoKey>();
    return {
        entries,
        async put(link, id, key) {
            entries.set(`${link}/${id}`, key);
        },
        async get(link, id) {
            return entries.get(`${link}/${id}`);
        },
        async fileIds(link) {
            return [...entries.keys()].filter(k => k.startsWith(`${link}/`)).map(k => Number(k.split('/')[1]));
        },
        async remove(link, ids) {
            ids.forEach(id => entries.delete(`${link}/${id}`));
        },
    };
}

describe('uploader keys', () => {
    it('names a link by the SHA-256 of its token', async () => {
        expect(await linkHash('abc')).toBe('ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad');
    });

    it('keeps non-extractable keys and never the token', async () => {
        const store = memoryStore();
        await keepUploaderKey(store, 'shr-token', 5, newFileKey());
        const key = await uploaderKey(store, 'shr-token', 5);
        expect(key?.extractable).toBe(false);
        expect(key?.usages.sort()).toEqual(['deriveBits', 'deriveKey']);
        expect([...store.entries.keys()].join()).not.toContain('shr-token');
        expect(await uploaderKey(store, 'other', 5)).toBeUndefined();
    });

    it('forgets the keys of files no longer sent, or of a link that is gone', async () => {
        const store = memoryStore();
        for (const id of [1, 2, 3]) {
            await keepUploaderKey(store, 't', id, newFileKey());
        }
        await keepUploaderKey(store, 'u', 9, newFileKey());
        await pruneUploaderKeys(store, 't', new Set([2]));
        expect((await store.fileIds(await linkHash('t'))).sort()).toEqual([2]);
        await pruneUploaderKeys(store, 't', null);
        expect(await store.fileIds(await linkHash('t'))).toEqual([]);
        expect(await store.fileIds(await linkHash('u'))).toEqual([9]);
    });
});
