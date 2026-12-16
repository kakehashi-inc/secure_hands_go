// The key of an end-to-end file request link made by the browser: a new key
// pair wrapped for the recipients that the creator can reach at once (the
// creator, when a user recipient, and the groups of the link that the
// creator belongs to with a current generation of their key). The other
// recipients get their wraps afterwards from the pending shares.
import { api } from '../api/client';
import type { FileRequest, FileRequestMembers, RequestE2EKeyInput } from '../api/types';
import { toBase64Url } from '../crypto/bytes';
import type { EcdhKeyPair } from '../crypto/ecdh';
import { ensureGeneration } from './groupKeys';
import { cacheRequestKey, type UnlockedKey } from './keyState';
import { distributePendingShares, type ShareResult } from './pendingShares';
import { newRequestKey, type GroupTarget, type UserTarget } from './requestKeys';
import { currentGroupKey } from './uploadTarget';

/** The recipients of a link as its creator sees them. */
export interface LinkRecipients {
    /** The ID of the creator. */
    userId: number;
    /** The creator is a user recipient (the owner, a member user, an admin, or the creator of a shared link). */
    selfRecipient: boolean;
    /** The owner group and member groups of the link. */
    groupIds: readonly number[];
    /** The groups of the creator. */
    myGroupIds: readonly number[];
    /** The owner group, whose first generation the creator makes when it has none. */
    ownerGroupId: number | null;
}

/** The reads and writes of the key, given so that tests can replace them. */
export interface RequestKeyIo {
    currentGroupKey(groupId: number): Promise<{ groupKeyId: number; publicKey: string } | null>;
    firstGeneration(groupId: number): Promise<{ groupKeyId: number; publicKey: string }>;
}

const browserIo: RequestKeyIo = {
    currentGroupKey: groupId => currentGroupKey(groupId, true),
    async firstGeneration(groupId) {
        const { generation } = await ensureGeneration(groupId);
        return { groupKeyId: generation.group_key_id, publicKey: generation.public_key };
    },
};

/** Thrown when nobody the creator can reach would hold the new link key. */
export class NoLinkKeyHolder extends Error {
    constructor() {
        super('no recipient of the link can be given its key');
        this.name = 'NoLinkKeyHolder';
    }
}

/**
 * Returns a new key pair of a link and its e2e_key body, wrapped for the
 * creator u when it is a user recipient and for the groups of the link
 * that the creator belongs to with a current generation (the owner group
 * gets its first generation when it has none).
 */
export async function linkKeyFor(
    r: LinkRecipients,
    u: UnlockedKey,
    io: RequestKeyIo = browserIo
): Promise<{ pair: EcdhKeyPair; input: RequestE2EKeyInput }> {
    const users: UserTarget[] = r.selfRecipient
        ? [{ user_id: r.userId, user_key_id: u.userKeyId, ecdh_public_key: toBase64Url(u.key.keyPair.publicKey) }]
        : [];
    const groups: GroupTarget[] = [];
    for (const id of new Set(r.groupIds)) {
        if (!r.myGroupIds.includes(id)) {
            continue;
        }
        let current = await io.currentGroupKey(id);
        if (current === null && id === r.ownerGroupId) {
            current = await io.firstGeneration(id);
        }
        if (current !== null) {
            groups.push({ group_id: id, group_key_id: current.groupKeyId, public_key: current.publicKey });
        }
    }
    if (users.length === 0 && groups.length === 0) {
        throw new NoLinkKeyHolder();
    }
    return newRequestKey(users, groups);
}

/** Returns the recipients of an existing link as its editor u sees them. */
export async function existingRecipients(
    link: Pick<FileRequest, 'id' | 'owner_user' | 'owner_group' | 'owner_kind'>,
    me: { id: number; groupIds: readonly number[]; admin: boolean }
): Promise<LinkRecipients> {
    const members = await api<FileRequestMembers>(`/file-requests/${link.id}/members`);
    const ownerGroupId = link.owner_group?.id ?? null;
    return {
        userId: me.id,
        selfRecipient: me.admin || link.owner_user?.id === me.id || members.users.some(m => m.id === me.id),
        groupIds: [...(ownerGroupId === null ? [] : [ownerGroupId]), ...members.groups.map(g => g.id)],
        myGroupIds: me.groupIds,
        ownerGroupId,
    };
}

/**
 * Keeps the opened key pair of the new link key of link in the tab and
 * hands it to the recipients still waiting for it.
 */
export async function afterLinkKey(link: FileRequest, pair: EcdhKeyPair): Promise<ShareResult | null> {
    if (link.e2e_key === null) {
        return null;
    }
    cacheRequestKey(link.e2e_key.request_key_id, pair);
    return distributePendingShares(link.id);
}
