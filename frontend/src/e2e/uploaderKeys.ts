// The file keys of the files that this browser sent through end-to-end file
// request links, so that their sender can download, rename and comment on
// them later: each key is kept in IndexedDB (database secure_hands, store
// uploader_keys, key [SHA-256 of the link token in hex, file ID]) as a
// non-extractable HKDF CryptoKey. The key bytes themselves are never
// stored, and neither is the link token.
import { importFileKey } from '../crypto/envelope';
import type { Bytes } from '../crypto/bytes';

const DATABASE = 'secure_hands';
const STORE = 'uploader_keys';

/** Where the keys live, given so that tests can replace IndexedDB. */
export interface UploaderKeyStore {
    put(link: string, fileId: number, key: CryptoKey): Promise<void>;
    get(link: string, fileId: number): Promise<CryptoKey | undefined>;
    /** Returns the file IDs with a key for the link. */
    fileIds(link: string): Promise<number[]>;
    remove(link: string, fileIds: readonly number[]): Promise<void>;
}

/** Returns the SHA-256 of the link token in lower-case hex, the name of the link in the store. */
export async function linkHash(token: string): Promise<string> {
    const digest = new Uint8Array(await crypto.subtle.digest('SHA-256', new TextEncoder().encode(token)));
    return [...digest].map(b => b.toString(16).padStart(2, '0')).join('');
}

function done<T>(req: IDBRequest<T>): Promise<T> {
    return new Promise((resolve, reject) => {
        req.onsuccess = () => resolve(req.result);
        req.onerror = () => reject(req.error ?? new Error('IndexedDB request failed'));
    });
}

function finished(tx: IDBTransaction): Promise<void> {
    return new Promise((resolve, reject) => {
        tx.oncomplete = () => resolve();
        tx.onerror = () => reject(tx.error ?? new Error('IndexedDB transaction failed'));
        tx.onabort = () => reject(tx.error ?? new Error('IndexedDB transaction aborted'));
    });
}

/** Returns the store in the IndexedDB of the browser, or null where the browser has none. */
export function browserUploaderKeys(): UploaderKeyStore | null {
    if (typeof indexedDB === 'undefined') {
        return null;
    }
    let db: Promise<IDBDatabase> | null = null;
    const open = (): Promise<IDBDatabase> => {
        db ??= new Promise((resolve, reject) => {
            const req = indexedDB.open(DATABASE, 1);
            req.onupgradeneeded = () => {
                if (!req.result.objectStoreNames.contains(STORE)) {
                    req.result.createObjectStore(STORE);
                }
            };
            req.onsuccess = () => resolve(req.result);
            req.onerror = () => reject(req.error ?? new Error('IndexedDB cannot be opened'));
        });
        return db;
    };
    const range = (link: string) => IDBKeyRange.bound([link, 0], [link, Number.MAX_SAFE_INTEGER]);
    return {
        async put(link, fileId, key) {
            const tx = (await open()).transaction(STORE, 'readwrite');
            tx.objectStore(STORE).put(key, [link, fileId]);
            await finished(tx);
        },
        async get(link, fileId) {
            const tx = (await open()).transaction(STORE, 'readonly');
            const value: unknown = await done(tx.objectStore(STORE).get([link, fileId]));
            return value instanceof CryptoKey ? value : undefined;
        },
        async fileIds(link) {
            const tx = (await open()).transaction(STORE, 'readonly');
            const keys = await done(tx.objectStore(STORE).getAllKeys(range(link)));
            return keys.map(k => (Array.isArray(k) ? Number(k[1]) : NaN)).filter(Number.isSafeInteger);
        },
        async remove(link, fileIds) {
            const tx = (await open()).transaction(STORE, 'readwrite');
            const store = tx.objectStore(STORE);
            for (const id of fileIds) {
                store.delete([link, id]);
            }
            await finished(tx);
        },
    };
}

/** Keeps the file key of the file fileId sent through the link with token as a non-extractable CryptoKey. */
export async function keepUploaderKey(
    store: UploaderKeyStore,
    token: string,
    fileId: number,
    fileKey: Bytes
): Promise<void> {
    await store.put(await linkHash(token), fileId, await importFileKey(fileKey));
}

/** Returns the kept file key of the file fileId sent through the link with token. */
export async function uploaderKey(
    store: UploaderKeyStore,
    token: string,
    fileId: number
): Promise<CryptoKey | undefined> {
    return store.get(await linkHash(token), fileId);
}

/**
 * Forgets the keys of the link with token whose files are not in sent (the
 * IDs of the files the sender still has); sent null forgets them all, for
 * a link that no longer exists.
 */
export async function pruneUploaderKeys(
    store: UploaderKeyStore,
    token: string,
    sent: ReadonlySet<number> | null
): Promise<void> {
    const link = await linkHash(token);
    const ids = await store.fileIds(link);
    const gone = sent === null ? ids : ids.filter(id => !sent.has(id));
    if (gone.length > 0) {
        await store.remove(link, gone);
    }
}
