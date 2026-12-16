import { describe, expect, it } from 'vitest';
import { fromBase64Url, toBase64Url } from '../crypto/bytes';
import { EcdhKeyPair } from '../crypto/ecdh';
import { newFileKey } from '../crypto/envelope';
import { ownerEnvelope, type EnvelopeIo } from './ownerEnvelope';

function io(current: EcdhKeyPair | null, unlocked: boolean, created: number[]): EnvelopeIo {
    let pair = current;
    return {
        unlocked: () => unlocked,
        async currentGroupKey() {
            return pair === null ? null : { groupKeyId: 3, publicKey: toBase64Url(pair.publicKey) };
        },
        async firstGeneration(groupId) {
            created.push(groupId);
            pair = await EcdhKeyPair.generate();
            return { groupKeyId: 3, publicKey: toBase64Url(pair.publicKey) };
        },
    };
}

describe('ownerEnvelope', () => {
    it('wraps the file key for the current generation of a group', async () => {
        const pair = await EcdhKeyPair.generate();
        const fileKey = newFileKey();
        const env = await ownerEnvelope(
            fileKey,
            { kind: 'group', groupId: 1, member: false },
            false,
            io(pair, false, [])
        );
        expect(env?.group_key_id).toBe(3);
        expect(await pair.open('group-file-key', fromBase64Url(env?.wrapped_key ?? ''))).toEqual(fileKey);
    });

    it('makes the first generation only when asked, for an unlocked member', async () => {
        const created: number[] = [];
        expect(
            await ownerEnvelope(
                newFileKey(),
                { kind: 'group', groupId: 4, member: true },
                false,
                io(null, true, created)
            )
        ).toBeNull();
        expect(
            await ownerEnvelope(
                newFileKey(),
                { kind: 'group', groupId: 4, member: false },
                true,
                io(null, true, created)
            )
        ).toBeNull();
        const env = await ownerEnvelope(
            newFileKey(),
            { kind: 'group', groupId: 4, member: true },
            true,
            io(null, true, created)
        );
        expect(created).toEqual([4]);
        expect(env?.group_key_id).toBe(3);
    });

    it('has no user envelope while the E2E key is locked', async () => {
        expect(await ownerEnvelope(newFileKey(), { kind: 'user' }, true, io(null, false, []))).toBeNull();
    });
});
