// The search of end-to-end file names: the server cannot read them, so the
// page reads the name index of the list (up to 5,000 files), opens the
// names with the keys of this tab and matches them like the server matches
// plain names (the words of the keyword, each a part of the folded name).
import { api, type Query } from '../api/client';
import type { E2EIndex, E2EIndexEntry } from '../api/types';
import { fromBase64Url, type Bytes } from '../crypto/bytes';
import { verifyFileKey } from '../crypto/envelope';
import { openFileKey } from './fileKeys';
import { fetchKeyring, openKeyring } from './groupKeys';
import { cachedGroupKey, cachedRequestKey, getUnlocked } from './keyState';
import { openMeta, type OpenedMeta } from './names';
import { openRequestKeys } from './requestKeys';

/** The most words of a keyword, as the server takes them. */
export const MAX_QUERY_WORDS = 5;

/** Returns the folded form of a name: NFKC, then lower case. */
export function foldName(name: string): string {
    return name.normalize('NFKC').toLowerCase();
}

/** Returns the folded words of the keyword q, at most MAX_QUERY_WORDS. */
export function queryWords(q: string): string[] {
    return foldName(q)
        .split(/\s+/u)
        .filter(w => w !== '')
        .slice(0, MAX_QUERY_WORDS);
}

/** Reports whether every word is a part of the folded name. */
export function nameMatches(name: string, words: readonly string[]): boolean {
    const folded = foldName(name);
    return words.every(w => folded.includes(w));
}

/** Returns the query of the name index for the query string of a list: without q, cursor, limit and with_total. */
export function indexQuery(qs: string): Query {
    const out: Query = {};
    for (const [k, v] of new URLSearchParams(qs)) {
        if (k !== 'q' && k !== 'cursor' && k !== 'limit' && k !== 'with_total') {
            out[k] = v;
        }
    }
    return out;
}

/** Returns the file key of an entry of the index with the keys of this tab, or null when the tab cannot open it. */
async function entryKey(e: E2EIndexEntry): Promise<Bytes | null> {
    const env = e.envelope;
    if (env === null) {
        return null;
    }
    if (env.user_key_id !== undefined) {
        const r = await openFileKey({ id: e.id, e2e_header: e.e2e_header, e2e_envelope: env });
        return 'key' in r ? r.key : null;
    }
    const pair =
        env.group_key_id !== undefined
            ? cachedGroupKey(env.group_key_id)
            : env.request_key_id !== undefined
              ? cachedRequestKey(env.request_key_id)
              : undefined;
    if (pair === undefined) {
        return null;
    }
    const key = await pair.open(
        env.group_key_id !== undefined ? 'group-file-key' : 'request-file-key',
        fromBase64Url(env.wrapped_key)
    );
    await verifyFileKey(fromBase64Url(e.e2e_header), key);
    return key;
}

/** A file of the index whose name matched. */
export interface IndexHit {
    id: number;
    meta: OpenedMeta;
}

/** The outcome of a search of the index. */
export interface IndexSearch {
    hits: IndexHit[];
    /** More than 5,000 files matched the conditions; only the newest were searched. */
    truncated: boolean;
    /** The files whose names this tab could not open. */
    unopened: number;
}

/** The keys to open before the search: the groups of the user and the links of the list. */
export interface SearchKeys {
    groupIds: readonly number[];
    requestIds: readonly number[];
}

/**
 * Searches the end-to-end files of the index at path (the list of sent or
 * received files) under query for the keyword q, opening their names with
 * the keys of this tab.
 */
export async function searchE2EIndex(
    path: '/files/e2e-index' | '/received-files/e2e-index',
    query: Query,
    q: string,
    keys: SearchKeys
): Promise<IndexSearch> {
    const words = queryWords(q);
    const u = getUnlocked();
    const index = await api<E2EIndex>(path, { query });
    if (u !== null) {
        for (const id of keys.groupIds) {
            try {
                await openKeyring(await fetchKeyring(id), u);
            } catch {
                // A group whose key the user does not hold leaves its files unopened.
            }
        }
        for (const id of keys.requestIds) {
            try {
                await openRequestKeys(id);
            } catch {
                // A link whose keys the user cannot read leaves its files unopened.
            }
        }
    }
    const hits: IndexHit[] = [];
    let unopened = 0;
    for (const e of index.items) {
        let meta: OpenedMeta | null;
        try {
            const key = await entryKey(e);
            meta = key === null ? null : await openMeta(key, e.e2e_header, e.e2e_meta);
        } catch {
            meta = null;
        }
        if (meta === null) {
            unopened++;
        } else if (nameMatches(meta.name, words)) {
            hits.push({ id: e.id, meta });
        }
    }
    return { hits, truncated: index.truncated, unopened };
}
