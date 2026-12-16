// The end-to-end keys that this tab has unlocked: the user key (UMK and ECDH
// key pair) of the signed-in user, and the key pairs of the group key
// generations and link keys opened with it. They live in the memory of the
// tab only: nothing is written to any storage, and a reload locks again.
import { useSyncExternalStore } from 'react';
import type { EcdhKeyPair } from '../crypto/ecdh';
import type { UserKey } from '../crypto/userKey';

/** The unlocked user key and the ID of its user_e2e_keys row. */
export interface UnlockedKey {
    userKeyId: number;
    key: UserKey;
}

let unlocked: UnlockedKey | null = null;
const groupKeys = new Map<number, EcdhKeyPair>();
const requestKeys = new Map<number, EcdhKeyPair>();
const listeners = new Set<() => void>();

function changed(): void {
    for (const l of listeners) {
        l();
    }
}

/** Keeps key as the unlocked user key of the tab; the key pairs opened with another key are dropped. */
export function setUnlocked(key: UnlockedKey): void {
    if (unlocked?.userKeyId !== key.userKeyId) {
        groupKeys.clear();
        requestKeys.clear();
    }
    unlocked = key;
    changed();
}

/** Forgets the user key and every key pair opened with it. */
export function lockE2E(): void {
    unlocked = null;
    groupKeys.clear();
    requestKeys.clear();
    changed();
}

/** Returns the unlocked user key, or null. */
export function getUnlocked(): UnlockedKey | null {
    return unlocked;
}

/** Returns the key pair of the group key generation id that this tab opened, or undefined. */
export function cachedGroupKey(id: number): EcdhKeyPair | undefined {
    return groupKeys.get(id);
}

/** Keeps the key pairs of group key generations by their IDs. */
export function cacheGroupKeys(keys: ReadonlyMap<number, EcdhKeyPair>): void {
    for (const [id, pair] of keys) {
        groupKeys.set(id, pair);
    }
}

/** Returns the key pair of the link key id that this tab opened, or undefined. */
export function cachedRequestKey(id: number): EcdhKeyPair | undefined {
    return requestKeys.get(id);
}

/** Keeps the key pair of the link key id. */
export function cacheRequestKey(id: number, pair: EcdhKeyPair): void {
    requestKeys.set(id, pair);
}

/** Calls listener whenever the unlocked user key changes; returns the function that stops it. */
export function subscribeUnlocked(listener: () => void): () => void {
    listeners.add(listener);
    return () => listeners.delete(listener);
}

/** Returns the unlocked user key of the tab and follows its changes. */
export function useUnlocked(): UnlockedKey | null {
    return useSyncExternalStore(subscribeUnlocked, getUnlocked);
}
