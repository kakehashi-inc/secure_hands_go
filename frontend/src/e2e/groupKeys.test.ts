import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { toBase64Url } from '../crypto/bytes';
import { EcdhKeyPair } from '../crypto/ecdh';
import { ensureGeneration } from './groupKeys';
import { lockE2E, setUnlocked } from './keyState';

/** A generation of the fake server. */
interface Generation {
    group_key_id: number;
    public_key: string;
    prev_group_key_id: number | null;
    prev_private_wrapped: string | null;
    fingerprint: string;
    created_at: string;
    retired_at: string | null;
}

let generations: Generation[];
let posts: number;
/** Called before a POST is answered; returns true to answer 409 group_key_changed instead. */
let beforePost: () => boolean;
let memberKey: string;

/** Returns a JSON answer. */
function answer(body: unknown, status = 200): Response {
    return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
}

/** Adds a generation with publicKey to the fake server and returns it. */
function addGeneration(publicKey: string): Generation {
    const gen: Generation = {
        group_key_id: generations.length + 1,
        public_key: publicKey,
        prev_group_key_id: null,
        prev_private_wrapped: null,
        fingerprint: 'f',
        created_at: '2026-01-01T00:00:00Z',
        retired_at: null,
    };
    generations.push(gen);
    return gen;
}

beforeEach(async () => {
    generations = [];
    posts = 0;
    beforePost = () => false;
    const user = await EcdhKeyPair.generate();
    memberKey = toBase64Url(user.publicKey);
    setUnlocked({ userKeyId: 7, key: { umk: new Uint8Array(32), keyPair: user } });
    vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
        if (!url.endsWith('/me/groups/3/e2e-keys')) {
            return answer({ error: { code: 'not_found' } }, 404);
        }
        if (init?.method === 'POST') {
            posts++;
            // The answer comes after a turn of the event loop, as a real request does.
            await new Promise(resolve => setTimeout(resolve, 5));
            if (beforePost() || generations.some(g => g.retired_at === null)) {
                return answer({ error: { code: 'state_conflict', params: { reason: 'group_key_changed' } } }, 409);
            }
            const body = JSON.parse(String(init.body)) as { public_key: string };
            return answer(addGeneration(body.public_key));
        }
        return answer({
            group_id: 3,
            generations: [...generations].reverse(),
            members: [
                {
                    id: 1,
                    display_name: 'a',
                    user_key_id: 7,
                    ecdh_public_key: memberKey,
                    e2e_status: generations.length > 0 ? 'ready' : 'no_group_key',
                },
            ],
            my_share: null,
            e2e_rekey_suggested_at: null,
        });
    });
});

afterEach(() => {
    vi.unstubAllGlobals();
    lockE2E();
});

describe('ensureGeneration', () => {
    it('makes one first generation when the hand-out and an upload ask at the same time', async () => {
        const [handOut, upload] = await Promise.all([ensureGeneration(3), ensureGeneration(3)]);
        expect(posts).toBe(1);
        expect(handOut.created).toBe(true);
        expect(upload).toEqual({ generation: handOut.generation, created: false });
    });

    it('uses the generation that another device made after the key was read', async () => {
        beforePost = () => (addGeneration('elsewhere'), true);
        const got = await ensureGeneration(3);
        expect(posts).toBe(1);
        expect(got.created).toBe(false);
        expect(got.generation.public_key).toBe('elsewhere');
    });

    it('keeps a current generation that a member holds', async () => {
        addGeneration('held');
        expect(await ensureGeneration(3, 'unheld')).toEqual({ generation: generations[0], created: false });
        expect(posts).toBe(0);
    });
});
