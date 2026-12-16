// The group keys of the groups of the signed-in user through
// /me/groups/{id}/e2e-keys: the browser opens its own wrap of the current
// generation with the unlocked user key, walks back to the older
// generations, makes new generations and hands the current one to members.
import { api, isApiError } from '../api/client';
import { invalidate } from '../api/query';
import type { GroupKeyCreate, GroupKeyGeneration, GroupKeyring, GroupKeySharesInput, UserKeyShare } from '../api/types';
import { fromBase64Url, toBase64Url } from '../crypto/bytes';
import { newGroupGeneration, sealForPublicKey, unwrapGroupGenerations, type EcdhKeyPair } from '../crypto/ecdh';
import { cachedGroupKey, cacheGroupKeys, getUnlocked, type UnlockedKey } from './keyState';

/** A member that waits for a wrap: the user, the ID of the user's E2E key and its public key. */
export interface WaitingMember {
    user_id: number;
    user_key_id: number;
    ecdh_public_key: string;
}

/** The error of a group key operation that needs the unlocked user key or a wrap the caller lacks. */
export class GroupKeyUnavailable extends Error {
    constructor() {
        super('the group key is not available to this user');
        this.name = 'GroupKeyUnavailable';
    }
}

/** Returns the key generations of the group, the wraps for the members and the wrap of the caller. */
export function fetchKeyring(groupId: number): Promise<GroupKeyring> {
    return api<GroupKeyring>(`/me/groups/${groupId}/e2e-keys`);
}

/** Returns the current generation of keyring (the newest one that is not retired), or null. */
export function currentGeneration(keyring: GroupKeyring): GroupKeyGeneration | null {
    return keyring.generations.find(g => g.retired_at === null) ?? null;
}

/**
 * Opens the generations of keyring that the wrap of the caller reaches with
 * the unlocked user key u, keeps them in the tab and returns them by ID. A
 * caller without a wrap for u gets none.
 */
export async function openKeyring(keyring: GroupKeyring, u: UnlockedKey): Promise<Map<number, EcdhKeyPair>> {
    const share = keyring.my_share;
    if (share === null || share.user_key_id !== u.userKeyId) {
        return new Map();
    }
    const gen = keyring.generations.find(g => g.group_key_id === share.group_key_id);
    if (gen === undefined) {
        return new Map();
    }
    const pair = await u.key.keyPair.openKeyPair(
        'group-key-share',
        fromBase64Url(share.wrapped_private_key),
        fromBase64Url(gen.public_key)
    );
    const { keys } = await unwrapGroupGenerations(
        keyring.generations.map(g => ({
            id: g.group_key_id,
            publicKey: fromBase64Url(g.public_key),
            prevId: g.prev_group_key_id,
            prevPrivateWrapped: g.prev_private_wrapped === null ? null : fromBase64Url(g.prev_private_wrapped),
        })),
        share.group_key_id,
        pair
    );
    cacheGroupKeys(keys);
    return keys;
}

/**
 * Returns the key pair of the generation groupKeyId of the group, opened
 * with the unlocked user key, or null when the tab cannot open it.
 */
export async function groupKeyPair(groupId: number, groupKeyId: number): Promise<EcdhKeyPair | null> {
    const cached = cachedGroupKey(groupKeyId);
    if (cached !== undefined) {
        return cached;
    }
    const u = getUnlocked();
    if (u === null) {
        return null;
    }
    const keys = await openKeyring(await fetchKeyring(groupId), u);
    return keys.get(groupKeyId) ?? null;
}

/** Returns the wraps of the private scalar of pair for every member of keyring that has an E2E key. */
async function memberShares(keyring: GroupKeyring, pair: EcdhKeyPair): Promise<UserKeyShare[]> {
    const shares: UserKeyShare[] = [];
    for (const m of keyring.members) {
        if (m.user_key_id === null || m.ecdh_public_key === null) {
            continue;
        }
        shares.push({
            user_id: m.id,
            user_key_id: m.user_key_id,
            wrapped_private_key: toBase64Url(
                await sealForPublicKey('group-key-share', fromBase64Url(m.ecdh_public_key), pair.privateScalar)
            ),
        });
    }
    return shares;
}

/** The generation operations of this tab by group, each starting once the one before it ended. */
const generationRuns = new Map<number, Promise<unknown>>();

/** Runs fn after the generation operations on the group that this tab started before it. */
function serialized<T>(groupId: number, fn: () => Promise<T>): Promise<T> {
    const run = (generationRuns.get(groupId) ?? Promise.resolve()).catch(() => {}).then(fn);
    const tail = run.catch(() => {});
    generationRuns.set(groupId, tail);
    void tail.then(() => {
        if (generationRuns.get(groupId) === tail) {
            generationRuns.delete(groupId);
        }
    });
    return run;
}

/** Reports whether a member of keyring holds its current generation. */
function currentHeld(keyring: GroupKeyring): boolean {
    return currentGeneration(keyring) !== null && keyring.members.some(m => m.e2e_status === 'ready');
}

/**
 * Makes a new generation of the group whose key is keyring with the
 * unlocked user key u and wraps it for every member with an E2E key, the
 * caller included. When a member holds the current generation, the caller
 * must hold it too and the new generation wraps it (the old generations
 * stay readable); when there is none or nobody holds it, the new generation
 * starts a new chain.
 */
async function makeGeneration(groupId: number, keyring: GroupKeyring, u: UnlockedKey): Promise<GroupKeyGeneration> {
    const current = currentGeneration(keyring);
    let prev: EcdhKeyPair | null = null;
    if (current !== null && currentHeld(keyring)) {
        prev = (await openKeyring(keyring, u)).get(current.group_key_id) ?? null;
        if (prev === null) {
            throw new GroupKeyUnavailable();
        }
    }
    const { keyPair, prevPrivateWrapped } = await newGroupGeneration(prev);
    const body: GroupKeyCreate = {
        public_key: toBase64Url(keyPair.publicKey),
        shares: await memberShares(keyring, keyPair),
    };
    if (prev !== null && current !== null && prevPrivateWrapped !== null) {
        body.prev_group_key_id = current.group_key_id;
        body.prev_private_wrapped = toBase64Url(prevPrivateWrapped);
    }
    const created = await api<GroupKeyGeneration>(`/me/groups/${groupId}/e2e-keys`, { method: 'POST', body });
    cacheGroupKeys(new Map([[created.group_key_id, keyPair]]));
    invalidate('me');
    invalidate(`groups/${groupId}`);
    return created;
}

/** Returns the unlocked user key, or throws GroupKeyUnavailable. */
function unlockedOrThrow(): UnlockedKey {
    const u = getUnlocked();
    if (u === null) {
        throw new GroupKeyUnavailable();
    }
    return u;
}

/**
 * Makes a new generation of the group key for every member with an E2E
 * key (makeGeneration), after the generation operations of this tab on the
 * group that started before. Returns the new generation.
 */
export function createGeneration(groupId: number): Promise<GroupKeyGeneration> {
    return serialized(groupId, async () => {
        const u = unlockedOrThrow();
        return makeGeneration(groupId, await fetchKeyring(groupId), u);
    });
}

/**
 * Returns the current generation of the group key, made first when the
 * group has none ('first'), or also when nobody holds the current one
 * ('unheld'). It waits for the generation operations of this tab on the
 * group that started before and reads the key again, so a generation that
 * appeared meanwhile is used instead of a new one; a 409 group_key_changed
 * (a generation that another tab or device made) reads it again once.
 */
export function ensureGeneration(
    groupId: number,
    need: 'first' | 'unheld' = 'first'
): Promise<{ generation: GroupKeyGeneration; created: boolean }> {
    return serialized(groupId, async () => {
        const u = unlockedOrThrow();
        for (let attempt = 0; ; attempt++) {
            const keyring = await fetchKeyring(groupId);
            const current = currentGeneration(keyring);
            if (current !== null && (need === 'first' || currentHeld(keyring))) {
                return { generation: current, created: false };
            }
            try {
                return { generation: await makeGeneration(groupId, keyring, u), created: true };
            } catch (e) {
                if (attempt > 0 || !isApiError(e, 'state_conflict') || e.params.reason !== 'group_key_changed') {
                    throw e;
                }
            }
        }
    });
}

/**
 * Wraps the generation groupKeyId of the group for the waiting members and
 * hands the wraps over. Returns how many were handed over.
 */
export async function shareGroupKey(
    groupId: number,
    groupKeyId: number,
    members: readonly WaitingMember[]
): Promise<number> {
    if (members.length === 0) {
        return 0;
    }
    const pair = await groupKeyPair(groupId, groupKeyId);
    if (pair === null) {
        throw new GroupKeyUnavailable();
    }
    const body: GroupKeySharesInput = { group_key_id: groupKeyId, shares: [] };
    for (const m of members) {
        body.shares.push({
            user_id: m.user_id,
            user_key_id: m.user_key_id,
            wrapped_private_key: toBase64Url(
                await sealForPublicKey('group-key-share', fromBase64Url(m.ecdh_public_key), pair.privateScalar)
            ),
        });
    }
    await api(`/me/groups/${groupId}/e2e-key-shares`, { method: 'POST', body });
    invalidate('me');
    return body.shares.length;
}

/** Returns the members of keyring that wait for the current generation. */
export function waitingMembers(keyring: GroupKeyring): WaitingMember[] {
    const out: WaitingMember[] = [];
    for (const m of keyring.members) {
        if (m.e2e_status === 'awaiting_share' && m.user_key_id !== null && m.ecdh_public_key !== null) {
            out.push({ user_id: m.id, user_key_id: m.user_key_id, ecdh_public_key: m.ecdh_public_key });
        }
    }
    return out;
}
