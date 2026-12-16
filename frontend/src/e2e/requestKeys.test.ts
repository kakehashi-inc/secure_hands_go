import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { toBase64Url } from '../crypto/bytes';
import { EcdhKeyPair, sealForPublicKey } from '../crypto/ecdh';
import { lockE2E, setUnlocked } from './keyState';
import { detachedRequestKeyPair } from './requestKeys';
import { fetchMyKey } from './userKeys';

let answers: unknown[];
let urls: string[];

beforeEach(() => {
    answers = [];
    urls = [];
    vi.stubGlobal('fetch', (url: string) => {
        urls.push(url);
        return Promise.resolve(
            new Response(JSON.stringify(answers.shift()), {
                status: 200,
                headers: { 'Content-Type': 'application/json' },
            })
        );
    });
});

afterEach(() => {
    vi.unstubAllGlobals();
    lockE2E();
});

describe('detachedRequestKeyPair', () => {
    it('opens the wrap of the detached link key for the user with its public key', async () => {
        const user = await EcdhKeyPair.generate();
        setUnlocked({ userKeyId: 7, key: { umk: new Uint8Array(32), keyPair: user } });
        const link = await EcdhKeyPair.generate();
        const wrapped = await sealForPublicKey('request-key-share', user.publicKey, link.privateScalar);
        answers.push({
            items: [
                {
                    request_key_id: 5,
                    public_key: toBase64Url(link.publicKey),
                    user_id: 3,
                    wrapped_private_key: toBase64Url(wrapped),
                },
            ],
        });
        const pair = await detachedRequestKeyPair(11, 5);
        expect(urls).toEqual(['/api/v1/received-files/11/request-key']);
        expect(pair === null ? null : toBase64Url(pair.publicKey)).toBe(toBase64Url(link.publicKey));
        // The opened pair stays in the tab.
        expect(await detachedRequestKeyPair(11, 5)).toBe(pair);
        expect(urls).toHaveLength(1);
    });

    it('returns null for a wrap of another key and while the user key is locked', async () => {
        expect(await detachedRequestKeyPair(11, 5)).toBeNull();
        expect(urls).toEqual([]);
        setUnlocked({ userKeyId: 7, key: { umk: new Uint8Array(32), keyPair: await EcdhKeyPair.generate() } });
        const link = await EcdhKeyPair.generate();
        const other = await EcdhKeyPair.generate();
        const wrapped = await sealForPublicKey('request-key-share', other.publicKey, link.privateScalar);
        answers.push({
            items: [
                {
                    request_key_id: 5,
                    public_key: toBase64Url(link.publicKey),
                    user_id: 3,
                    wrapped_private_key: toBase64Url(wrapped),
                },
            ],
        });
        expect(await detachedRequestKeyPair(11, 5)).toBeNull();
    });
});

describe('fetchMyKey', () => {
    it('reads null as no key', async () => {
        answers.push(null);
        expect(await fetchMyKey()).toBeNull();
        expect(urls).toEqual(['/api/v1/me/e2e-key']);
    });
});
