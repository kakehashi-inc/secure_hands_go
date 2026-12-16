// The end-to-end user key of the signed-in user through /me/e2e-key: the
// browser makes, unlocks and rewraps it, and the server keeps the wrapped
// values only. No passphrase, recovery key or UMK is ever sent.
import { api } from '../api/client';
import { invalidate, useQuery } from '../api/query';
import type { UserE2EKey, UserE2EKeyCreate, UserE2EKeyUpdate } from '../api/types';
import { fromBase64Url, toBase64Url } from '../crypto/bytes';
import {
    createUserKey,
    newRecoveryKey,
    unlockWithPassphrase,
    unlockWithRecoveryKey,
    wrapPassphrase,
    type UserKey,
    type UserKeyRecord,
} from '../crypto/userKey';
import { getUnlocked, lockE2E, setUnlocked, type UnlockedKey } from './keyState';

/** The query key of the user key. */
export const MY_KEY_QUERY = 'me/e2e-key';

/** Returns the user key of the signed-in user, or null when there is none. */
export function fetchMyKey(): Promise<UserE2EKey | null> {
    return api<UserE2EKey | null>('/me/e2e-key');
}

/** Reads the user key of the signed-in user (null when there is none). */
export function useMyKey() {
    return useQuery<UserE2EKey | null>(MY_KEY_QUERY, fetchMyKey);
}

/** Returns the stored form of a user key as the crypto functions take it. */
export function recordOf(k: UserE2EKey): UserKeyRecord {
    return {
        passphraseKdf: k.passphrase_kdf,
        umkByPassphrase: fromBase64Url(k.umk_by_passphrase),
        umkByRecovery: fromBase64Url(k.umk_by_recovery),
        ecdhPrivateWrapped: fromBase64Url(k.ecdh_private_wrapped),
        ecdhPublicKey: fromBase64Url(k.ecdh_public_key),
    };
}

/**
 * Makes a new user key for passphrase, stores its wrapped form, keeps it
 * unlocked in the tab and returns the recovery key to show once.
 */
export async function createMyKey(passphrase: string): Promise<string> {
    const { record, recoveryKey, userKey } = await createUserKey(passphrase);
    const body: UserE2EKeyCreate = {
        passphrase_kdf: record.passphraseKdf,
        umk_by_passphrase: toBase64Url(record.umkByPassphrase),
        umk_by_recovery: toBase64Url(record.umkByRecovery),
        ecdh_private_wrapped: toBase64Url(record.ecdhPrivateWrapped),
        ecdh_public_key: toBase64Url(record.ecdhPublicKey),
    };
    const created = await api<UserE2EKey>('/me/e2e-key', { method: 'PUT', body });
    setUnlocked({ userKeyId: created.user_key_id, key: userKey });
    invalidate('me');
    return recoveryKey;
}

/** How a user key is unlocked. */
export type UnlockMethod = 'passphrase' | 'recovery';

/**
 * Unlocks the user key k with a passphrase or a recovery key as typed and
 * keeps it in the tab. The E2EError of a wrong secret is thrown as is.
 */
export async function unlockMyKey(k: UserE2EKey, method: UnlockMethod, secret: string): Promise<UnlockedKey> {
    const record = recordOf(k);
    const key: UserKey =
        method === 'passphrase'
            ? await unlockWithPassphrase(record, secret)
            : await unlockWithRecoveryKey(record, secret);
    const value = { userKeyId: k.user_key_id, key };
    setUnlocked(value);
    return value;
}

/** Returns the unlocked user key, which must be the current key k. */
function unlockedFor(k: UserE2EKey): UnlockedKey {
    const u = getUnlocked();
    if (u === null || u.userKeyId !== k.user_key_id) {
        throw new Error('the user key is not unlocked');
    }
    return u;
}

/** Wraps the unlocked UMK with a new passphrase and stores it; the file envelopes stay as they are. */
export async function changePassphrase(k: UserE2EKey, passphrase: string): Promise<void> {
    const u = unlockedFor(k);
    const { passphraseKdf, umkByPassphrase } = await wrapPassphrase(u.key, passphrase);
    const body: UserE2EKeyUpdate = {
        version: k.version,
        passphrase_kdf: passphraseKdf,
        umk_by_passphrase: toBase64Url(umkByPassphrase),
    };
    await api('/me/e2e-key', { method: 'PATCH', body });
    invalidate(MY_KEY_QUERY);
}

/**
 * Wraps the unlocked UMK with a new recovery key, stores it (an important
 * operation that asks for the password again) and returns the recovery key
 * to show once. The old recovery key stops working at once.
 */
export async function rotateRecoveryKey(k: UserE2EKey): Promise<string> {
    const u = unlockedFor(k);
    const { recoveryKey, umkByRecovery } = await newRecoveryKey(u.key);
    const body: UserE2EKeyUpdate = { version: k.version, umk_by_recovery: toBase64Url(umkByRecovery) };
    await api('/me/e2e-key', { method: 'PATCH', body });
    invalidate(MY_KEY_QUERY);
    return recoveryKey;
}

/** Revokes the user key (an important operation) and locks the tab. */
export async function resetMyKey(): Promise<void> {
    await api('/me/e2e-key', { method: 'DELETE' });
    lockE2E();
    invalidate('me');
}
