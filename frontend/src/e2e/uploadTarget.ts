// Where the owner envelope of an end-to-end upload of the signed-in pages
// goes: a group destination with a current generation of its key gets that
// generation, a member with an E2E key makes the first generation, and
// others upload with the link shown once; any other destination gets the
// UMK of the uploader, or the link shown once without an E2E key.
import { api } from '../api/client';
import type { GroupDetail, Me } from '../api/types';
import type { Destination } from '../lib/uploadSettings';
import type { EnvelopeTarget } from './fileKeys';
import { currentGeneration, ensureGeneration, fetchKeyring } from './groupKeys';
import { getUnlocked, type UnlockedKey } from './keyState';

/** The owner envelope of an upload, an upload whose link is shown once, or no upload. */
export type UploadTarget = { kind: 'envelope'; target: EnvelopeTarget } | { kind: 'once' } | { kind: 'cancel' };

/** The current generation of a group key: its ID and public key. */
export interface GroupKeyRef {
    groupKeyId: number;
    publicKey: string;
}

/** What the decision asks of the user and the server. */
export interface TargetInput {
    me: Pick<Me, 'groups'>;
    destination: Destination;
    /** The uploader has an E2E key. */
    hasUserKey: boolean;
    /** Asks the user to unlock the E2E key; null when the user cancels. */
    askUnlock(): Promise<UnlockedKey | null>;
    /** Tells the user that other members cannot show the link again; false when the user cancels. */
    confirmOnce(): Promise<boolean>;
}

/** The reads and writes of the decision, given so that tests can replace them. */
export interface TargetIo {
    unlocked(): UnlockedKey | null;
    currentGroupKey(groupId: number, member: boolean): Promise<GroupKeyRef | null>;
    firstGeneration(groupId: number): Promise<GroupKeyRef>;
}

/** Returns the current generation of the key of a group of the user, or of any group for an admin. */
export async function currentGroupKey(groupId: number, member: boolean): Promise<GroupKeyRef | null> {
    if (member) {
        const gen = currentGeneration(await fetchKeyring(groupId));
        return gen === null ? null : { groupKeyId: gen.group_key_id, publicKey: gen.public_key };
    }
    const g = await api<GroupDetail>(`/groups/${groupId}`);
    return g.e2e_key === null ? null : { groupKeyId: g.e2e_key.group_key_id, publicKey: g.e2e_key.public_key };
}

const browserIo: TargetIo = {
    unlocked: getUnlocked,
    currentGroupKey,
    async firstGeneration(groupId) {
        const { generation } = await ensureGeneration(groupId);
        return { groupKeyId: generation.group_key_id, publicKey: generation.public_key };
    },
};

/**
 * Returns the owner envelope of an end-to-end upload to input.destination,
 * asking to unlock the E2E key or to accept a link shown once when needed.
 */
export async function resolveUploadTarget(input: TargetInput, io: TargetIo = browserIo): Promise<UploadTarget> {
    const d = input.destination;
    if (d.kind === 'group') {
        const member = input.me.groups.some(g => g.id === d.groupId);
        const current = await io.currentGroupKey(d.groupId, member);
        if (current !== null) {
            return { kind: 'envelope', target: { kind: 'group', ...current } };
        }
        if (member && input.hasUserKey) {
            const u = io.unlocked() ?? (await input.askUnlock());
            if (u === null) {
                return { kind: 'cancel' };
            }
            return { kind: 'envelope', target: { kind: 'group', ...(await io.firstGeneration(d.groupId)) } };
        }
        return (await input.confirmOnce()) ? { kind: 'once' } : { kind: 'cancel' };
    }
    if (!input.hasUserKey) {
        return { kind: 'once' };
    }
    const u = io.unlocked() ?? (await input.askUnlock());
    return u === null ? { kind: 'cancel' } : { kind: 'envelope', target: { kind: 'user' } };
}
