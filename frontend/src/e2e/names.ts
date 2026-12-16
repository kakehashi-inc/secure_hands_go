// The names of end-to-end files, opened from their metadata envelopes with
// the file key and sanitized like the server sanitizes plain names. The
// opened names stay in the memory of the tab only.
import { useEffect, useSyncExternalStore } from 'react';
import { fromBase64Url } from '../crypto/bytes';
import { openFileMeta, verifyFileKey } from '../crypto/envelope';
import type { FileKey } from '../crypto/shc1';
import { sanitizeFileName } from '../lib/fileName';
import { openFileKey, type E2EFileRef } from './fileKeys';
import { subscribeUnlocked, useUnlocked } from './keyState';

/** The content of a metadata envelope, with the name sanitized. */
export interface OpenedMeta {
    name: string;
    type: string;
    /** The plaintext size. */
    size: number;
}

/** Returns the content of the metadata envelope meta of the file with the end-to-end header. */
export async function openMeta(fileKey: FileKey, header: string, meta: string): Promise<OpenedMeta> {
    const h = fromBase64Url(header);
    await verifyFileKey(h, fileKey);
    const m = await openFileMeta(fileKey, h, fromBase64Url(meta));
    return { name: sanitizeFileName(m.name), type: m.type, size: m.size };
}

/** A file whose name may be opened: its ID, end-to-end header, metadata envelope and owner envelope. */
export interface NamedE2EFile extends E2EFileRef {
    id: number;
    e2e: boolean;
    e2e_meta: string | null;
}

const opened = new Map<string, OpenedMeta | null>();
const listeners = new Set<() => void>();
let version = 0;

function keyOf(f: NamedE2EFile): string {
    return `${f.id}:${f.e2e_meta ?? ''}`;
}

function changed(): void {
    version++;
    for (const l of listeners) {
        l();
    }
}

// Names opened with a user key are forgotten when the key is locked or changes.
subscribeUnlocked(() => {
    opened.clear();
    changed();
});

/** Keeps the opened metadata of f, such as after an upload or a rename. */
export function rememberMeta(f: NamedE2EFile, meta: OpenedMeta): void {
    opened.set(keyOf(f), meta);
    changed();
}

/** Returns the opened metadata of f: undefined while unknown, null when it cannot be opened. */
export function knownMeta(f: NamedE2EFile): OpenedMeta | null | undefined {
    return opened.get(keyOf(f));
}

/** Opens the metadata of f with its owner envelope and keeps it; null when the user cannot open it. */
export async function loadMeta(f: NamedE2EFile): Promise<OpenedMeta | null> {
    const key = keyOf(f);
    if (opened.has(key)) {
        return opened.get(key) ?? null;
    }
    let meta: OpenedMeta | null = null;
    try {
        const r = await openFileKey(f);
        if ('key' in r && f.e2e_header !== null && f.e2e_meta !== null) {
            meta = await openMeta(r.key, f.e2e_header, f.e2e_meta);
        }
    } catch {
        meta = null;
    }
    opened.set(key, meta);
    changed();
    return meta;
}

/**
 * Opens the names of the end-to-end files among files while the user key
 * is unlocked, and returns a function that gives the opened metadata of a
 * file (undefined while unknown, null when it cannot be opened).
 */
export function useE2EMeta(files: readonly NamedE2EFile[]): (f: NamedE2EFile) => OpenedMeta | null | undefined {
    const unlocked = useUnlocked();
    useSyncExternalStore(
        l => {
            listeners.add(l);
            return () => listeners.delete(l);
        },
        () => version
    );
    const wanted = files.filter(f => f.e2e && f.e2e_meta !== null && !opened.has(keyOf(f)));
    const wantedKey = wanted.map(keyOf).join(',');
    useEffect(() => {
        if (unlocked === null || wantedKey === '') {
            return;
        }
        let stop = false;
        void (async () => {
            for (const f of wanted) {
                if (stop) {
                    return;
                }
                await loadMeta(f);
            }
        })();
        return () => {
            stop = true;
        };
        // wanted follows wantedKey.
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [unlocked, wantedKey]);
    return knownMeta;
}
