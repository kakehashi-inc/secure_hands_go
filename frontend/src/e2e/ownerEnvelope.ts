// The owner envelope of an end-to-end file for a new owner, made by the
// browser from the file key that the user opened: a duplicate needs one for
// its owner, and a change of owner may carry one.
import type { E2EEnvelope } from '../api/types';
import type { Bytes } from '../crypto/bytes';
import { sealEnvelope } from './fileKeys';
import { ensureGeneration } from './groupKeys';
import { getUnlocked } from './keyState';
import { currentGroupKey } from './uploadTarget';

/** The owner that an envelope is made for. */
export type EnvelopeOwner = { kind: 'user' } | { kind: 'group'; groupId: number; member: boolean };

/** The reads and writes of the envelope, given so that tests can replace them. */
export interface EnvelopeIo {
    unlocked(): boolean;
    currentGroupKey(groupId: number, member: boolean): Promise<{ groupKeyId: number; publicKey: string } | null>;
    firstGeneration(groupId: number): Promise<{ groupKeyId: number; publicKey: string }>;
}

const browserIo: EnvelopeIo = {
    unlocked: () => getUnlocked() !== null,
    currentGroupKey,
    async firstGeneration(groupId) {
        const { generation } = await ensureGeneration(groupId);
        return { groupKeyId: generation.group_key_id, publicKey: generation.public_key };
    },
};

/**
 * Returns the owner envelope of fileKey for owner: the current generation
 * of the key of a group (made first when firstGeneration is set and the
 * user is a member with an unlocked E2E key), or the UMK of the user. null
 * when none can be made.
 */
export async function ownerEnvelope(
    fileKey: Bytes,
    owner: EnvelopeOwner,
    firstGeneration: boolean,
    io: EnvelopeIo = browserIo
): Promise<E2EEnvelope | null> {
    if (owner.kind === 'user') {
        return io.unlocked() ? sealEnvelope(fileKey, { kind: 'user' }) : null;
    }
    let current = await io.currentGroupKey(owner.groupId, owner.member);
    if (current === null && firstGeneration && owner.member && io.unlocked()) {
        current = await io.firstGeneration(owner.groupId);
    }
    return current === null ? null : sealEnvelope(fileKey, { kind: 'group', ...current });
}
