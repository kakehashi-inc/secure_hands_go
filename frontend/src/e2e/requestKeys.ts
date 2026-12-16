// The key pairs of file request links with end-to-end encryption: the
// browser makes them, wraps the private scalar for the recipients (users
// with their E2E key, groups with their current group key generation) and
// opens the wraps of the caller to read the received files.
import { api } from '../api/client';
import type {
    DetachedRequestKeyList,
    KeyShare,
    KeySharesInput,
    RequestE2EKeyInput,
    RequestKeyWrapList,
} from '../api/types';
import { fromBase64Url, toBase64Url } from '../crypto/bytes';
import { EcdhKeyPair, sealForPublicKey } from '../crypto/ecdh';
import { groupKeyPair } from './groupKeys';
import { cachedRequestKey, cacheRequestKey, getUnlocked } from './keyState';

/** A user recipient that waits for a wrap of a link key. */
export interface UserTarget {
    user_id: number;
    user_key_id: number;
    ecdh_public_key: string;
}

/** A group recipient that waits for a wrap of a link key: its current generation. */
export interface GroupTarget {
    group_id: number;
    group_key_id: number;
    public_key: string;
}

/**
 * Opens the wraps of the link keys of the request that the caller can open
 * (its own wraps with the unlocked user key, the wraps of its groups with
 * their group keys), keeps them in the tab and returns them by link key ID.
 * A wrap that does not open is skipped.
 */
export async function openRequestKeys(requestId: number): Promise<Map<number, EcdhKeyPair>> {
    const u = getUnlocked();
    const out = new Map<number, EcdhKeyPair>();
    if (u === null) {
        return out;
    }
    const list = await api<RequestKeyWrapList>(`/file-requests/${requestId}/keys`);
    for (const w of list.items) {
        const cached = cachedRequestKey(w.request_key_id);
        if (cached !== undefined) {
            out.set(w.request_key_id, cached);
            continue;
        }
        try {
            let pair: EcdhKeyPair | null = null;
            if (w.user_key_id !== undefined && w.user_key_id === u.userKeyId) {
                pair = await u.key.keyPair.openKeyPair(
                    'request-key-share',
                    fromBase64Url(w.wrapped_private_key),
                    fromBase64Url(w.public_key)
                );
            } else if (w.group_id !== undefined && w.group_key_id !== undefined) {
                const group = await groupKeyPair(w.group_id, w.group_key_id);
                if (group !== null) {
                    pair = await group.openKeyPair(
                        'request-key-group-share',
                        fromBase64Url(w.wrapped_private_key),
                        fromBase64Url(w.public_key)
                    );
                }
            }
            if (pair !== null) {
                cacheRequestKey(w.request_key_id, pair);
                out.set(w.request_key_id, pair);
            }
        } catch {
            // A wrap that does not open (a key changed since) leaves the link key closed.
        }
    }
    return out;
}

/** Returns the key pair of the link key requestKeyId of the request, or null when the tab cannot open it. */
export async function requestKeyPair(requestId: number, requestKeyId: number): Promise<EcdhKeyPair | null> {
    return cachedRequestKey(requestKeyId) ?? (await openRequestKeys(requestId)).get(requestKeyId) ?? null;
}

/**
 * Returns the key pair of the detached link key requestKeyId of the received
 * file fileId (a file whose link was deleted), opened from the wrap of the
 * caller or of one of its groups, or null when the tab cannot open it.
 */
export async function detachedRequestKeyPair(fileId: number, requestKeyId: number): Promise<EcdhKeyPair | null> {
    const cached = cachedRequestKey(requestKeyId);
    if (cached !== undefined) {
        return cached;
    }
    const u = getUnlocked();
    if (u === null) {
        return null;
    }
    const list = await api<DetachedRequestKeyList>(`/received-files/${fileId}/request-key`);
    for (const w of list.items) {
        if (w.request_key_id !== requestKeyId) {
            continue;
        }
        try {
            let pair: EcdhKeyPair | null = null;
            if (w.user_id !== undefined) {
                pair = await u.key.keyPair.openKeyPair(
                    'request-key-share',
                    fromBase64Url(w.wrapped_private_key),
                    fromBase64Url(w.public_key)
                );
            } else if (w.group_id !== undefined && w.group_key_id !== undefined) {
                const group = await groupKeyPair(w.group_id, w.group_key_id);
                if (group !== null) {
                    pair = await group.openKeyPair(
                        'request-key-group-share',
                        fromBase64Url(w.wrapped_private_key),
                        fromBase64Url(w.public_key)
                    );
                }
            }
            if (pair !== null) {
                cacheRequestKey(requestKeyId, pair);
                return pair;
            }
        } catch {
            // A wrap that does not open (a key changed since) is skipped.
        }
    }
    return null;
}

/** Returns the wraps of the private scalar of pair for the user and group targets. */
export async function wrapsFor(
    pair: EcdhKeyPair,
    users: readonly UserTarget[],
    groups: readonly GroupTarget[]
): Promise<KeyShare[]> {
    const shares: KeyShare[] = [];
    for (const t of users) {
        shares.push({
            user_id: t.user_id,
            user_key_id: t.user_key_id,
            wrapped_private_key: toBase64Url(
                await sealForPublicKey('request-key-share', fromBase64Url(t.ecdh_public_key), pair.privateScalar)
            ),
        });
    }
    for (const t of groups) {
        shares.push({
            group_id: t.group_id,
            group_key_id: t.group_key_id,
            wrapped_private_key: toBase64Url(
                await sealForPublicKey('request-key-group-share', fromBase64Url(t.public_key), pair.privateScalar)
            ),
        });
    }
    return shares;
}

/**
 * Returns a new key pair of a link and its e2e_key body with the wraps for
 * the targets. The remaining recipients get their wraps afterwards from the
 * pending shares.
 */
export async function newRequestKey(
    users: readonly UserTarget[],
    groups: readonly GroupTarget[]
): Promise<{ pair: EcdhKeyPair; input: RequestE2EKeyInput }> {
    const pair = await EcdhKeyPair.generate();
    return {
        pair,
        input: { public_key: toBase64Url(pair.publicKey), shares: await wrapsFor(pair, users, groups) },
    };
}

/**
 * Wraps the link key requestKeyId of the request for the waiting users and
 * groups and hands the wraps over. Returns how many were handed over.
 */
export async function shareRequestKey(
    requestId: number,
    requestKeyId: number,
    users: readonly UserTarget[],
    groups: readonly GroupTarget[]
): Promise<number> {
    if (users.length === 0 && groups.length === 0) {
        return 0;
    }
    const pair = await requestKeyPair(requestId, requestKeyId);
    if (pair === null) {
        return 0;
    }
    const body: KeySharesInput = { request_key_id: requestKeyId, shares: await wrapsFor(pair, users, groups) };
    await api(`/file-requests/${requestId}/key-shares`, { method: 'POST', body });
    return body.shares.length;
}
