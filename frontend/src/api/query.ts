// A small cache of API reads shared by the components that show them. Each
// read has a key such as "me", "users?q=a" or "groups/3"; invalidate() reads
// the shown keys again (the change notifications use it) and drops the
// others, so they are read again when shown next.
import { useCallback, useSyncExternalStore } from 'react';

/** The state of one read. */
export interface QueryState<T> {
    data: T | undefined;
    error: unknown;
    /** True until the first answer (or error) of the key. */
    loading: boolean;
    /** True while a read is under way, also when data is already shown. */
    fetching: boolean;
}

interface Entry {
    state: QueryState<unknown>;
    fetcher: () => Promise<unknown>;
    listeners: Set<() => void>;
    /** Counts the reads asked for; an answer of an older read is ignored. */
    generation: number;
    inFlight: boolean;
}

const EMPTY: QueryState<never> = { data: undefined, error: undefined, loading: false, fetching: false };

const entries = new Map<string, Entry>();

function update(entry: Entry, patch: Partial<QueryState<unknown>>): void {
    entry.state = { ...entry.state, ...patch };
    for (const l of entry.listeners) {
        l();
    }
}

/** Reads the key now; a read already under way is replaced by this one. */
function load(key: string, entry: Entry): void {
    const generation = ++entry.generation;
    entry.inFlight = true;
    update(entry, { fetching: true, loading: entry.state.data === undefined && entry.state.error === undefined });
    entry.fetcher().then(
        data => {
            if (entries.get(key) === entry && generation === entry.generation) {
                entry.inFlight = false;
                update(entry, { data, error: undefined, loading: false, fetching: false });
            }
        },
        (error: unknown) => {
            if (entries.get(key) === entry && generation === entry.generation) {
                entry.inFlight = false;
                update(entry, { error, loading: false, fetching: false });
            }
        }
    );
}

function entryOf(key: string, fetcher: () => Promise<unknown>): Entry {
    let entry = entries.get(key);
    if (entry === undefined) {
        entry = {
            state: { data: undefined, error: undefined, loading: true, fetching: false },
            fetcher,
            listeners: new Set(),
            generation: 0,
            inFlight: false,
        };
        entries.set(key, entry);
    }
    entry.fetcher = fetcher;
    return entry;
}

/** Reports whether key is prefix or a key under it ("users" covers "users/3" and "users?q=a"). */
export function keyMatches(key: string, prefix: string): boolean {
    return key === prefix || key.startsWith(`${prefix}/`) || key.startsWith(`${prefix}?`);
}

/**
 * Starts to show key: the first listener of a key reads it, also when an
 * earlier answer is kept (that answer stays shown meanwhile). listener runs
 * on every change of the state; the returned function stops showing it.
 */
export function watchQuery(key: string, fetcher: () => Promise<unknown>, listener: () => void): () => void {
    const entry = entryOf(key, fetcher);
    if (entry.listeners.size === 0 && !entry.inFlight) {
        load(key, entry);
    }
    entry.listeners.add(listener);
    return () => {
        entry.listeners.delete(listener);
    };
}

/** Returns the state of key (an empty state for a key that was never shown). */
export function queryState(key: string): QueryState<unknown> {
    return entries.get(key)?.state ?? EMPTY;
}

/** Reads key now, also while it is not shown. */
export function refetchQuery(key: string, fetcher: () => Promise<unknown>): void {
    load(key, entryOf(key, fetcher));
}

/**
 * Returns the state of the read of key and keeps it up to date. A key is
 * read when a component starts to show it while no other one does; null
 * reads nothing.
 */
export function useQuery<T>(key: string | null, fetcher: () => Promise<T>): QueryState<T> & { refetch: () => void } {
    const subscribe = useCallback(
        (listener: () => void) => (key === null ? () => {} : watchQuery(key, fetcher, listener)),
        // The fetcher of a key reads the same thing; a new function for the
        // same key does not read again.
        // eslint-disable-next-line react-hooks/exhaustive-deps
        [key]
    );
    const getSnapshot = useCallback(() => (key === null ? EMPTY : queryState(key)), [key]);
    const state = useSyncExternalStore(subscribe, getSnapshot) as QueryState<T>;
    const refetch = useCallback(() => {
        if (key !== null) {
            refetchQuery(key, fetcher);
        }
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [key]);
    return { ...state, refetch };
}

/**
 * Reads again the shown keys under prefix (every key without prefix) and
 * drops the keys that nothing shows.
 */
export function invalidate(prefix?: string): void {
    for (const [key, entry] of [...entries]) {
        if (prefix !== undefined && !keyMatches(key, prefix)) {
            continue;
        }
        if (entry.listeners.size > 0) {
            load(key, entry);
        } else {
            entries.delete(key);
        }
    }
}

/** Replaces the data of key, as if it had been read. */
export function setQueryData<T>(key: string, data: T): void {
    const entry = entries.get(key);
    if (entry !== undefined) {
        entry.generation++;
        entry.inFlight = false;
        update(entry, { data, error: undefined, loading: false, fetching: false });
    }
}

/** Drops every key. */
export function clearQueries(): void {
    entries.clear();
}
