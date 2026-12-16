import { describe, expect, it } from 'vitest';
import { fromBase64Url, toBase64Url } from '../crypto/bytes';
import { EcdhKeyPair } from '../crypto/ecdh';
import type { UnlockedKey } from './keyState';
import { linkKeyFor, NoLinkKeyHolder, type RequestKeyIo } from './requestE2E';

async function unlocked(): Promise<UnlockedKey> {
    return { userKeyId: 7, key: { umk: new Uint8Array(32), keyPair: await EcdhKeyPair.generate() } };
}

function io(current: Map<number, EcdhKeyPair>, created: number[]): RequestKeyIo {
    return {
        async currentGroupKey(id) {
            const p = current.get(id);
            return p === undefined ? null : { groupKeyId: id * 10, publicKey: toBase64Url(p.publicKey) };
        },
        async firstGeneration(id) {
            created.push(id);
            const p = await EcdhKeyPair.generate();
            current.set(id, p);
            return { groupKeyId: id * 10, publicKey: toBase64Url(p.publicKey) };
        },
    };
}

describe('linkKeyFor', () => {
    it('wraps the link key for the creator and the groups of the creator', async () => {
        const u = await unlocked();
        const g1 = await EcdhKeyPair.generate();
        const created: number[] = [];
        const { pair, input } = await linkKeyFor(
            { userId: 3, selfRecipient: true, groupIds: [1, 2], myGroupIds: [1], ownerGroupId: null },
            u,
            io(new Map([[1, g1]]), created)
        );
        expect(input.public_key).toBe(toBase64Url(pair.publicKey));
        expect(input.shares).toHaveLength(2);
        const mine = input.shares.find(s => 'user_id' in s && s.user_id === 3);
        expect(mine !== undefined && 'user_key_id' in mine ? mine.user_key_id : null).toBe(7);
        const opened = await u.key.keyPair.openKeyPair(
            'request-key-share',
            fromBase64Url(mine?.wrapped_private_key ?? ''),
            pair.publicKey
        );
        expect(toBase64Url(opened.publicKey)).toBe(input.public_key);
        const group = input.shares.find(s => 'group_id' in s && s.group_id === 1);
        expect(group !== undefined && 'group_key_id' in group ? group.group_key_id : null).toBe(10);
        await g1.openKeyPair(
            'request-key-group-share',
            fromBase64Url(group?.wrapped_private_key ?? ''),
            pair.publicKey
        );
        expect(created).toEqual([]);
    });

    it('makes the first generation of the owner group when it has none', async () => {
        const created: number[] = [];
        const { input } = await linkKeyFor(
            { userId: 3, selfRecipient: false, groupIds: [4], myGroupIds: [4], ownerGroupId: 4 },
            await unlocked(),
            io(new Map(), created)
        );
        expect(created).toEqual([4]);
        expect(input.shares.map(s => ('group_id' in s ? s.group_id : null))).toEqual([4]);
    });

    it('refuses a link that nobody reachable would hold', async () => {
        await expect(
            linkKeyFor(
                { userId: 3, selfRecipient: false, groupIds: [5], myGroupIds: [], ownerGroupId: 5 },
                await unlocked(),
                io(new Map(), [])
            )
        ).rejects.toBeInstanceOf(NoLinkKeyHolder);
    });
});
