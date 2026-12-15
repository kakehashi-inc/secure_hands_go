// The record of the upload sessions that this tab has open, kept in
// sessionStorage so that the next page of the tab can cancel the ones that
// the page closing could not.

/** The sessionStorage key of the record. */
export const PENDING_KEY = 'secure_hands.pending_uploads';

/** The upload sessions of the tab that are not finished yet. */
export interface PendingStore {
    add(id: string): void;
    remove(id: string): void;
    list(): string[];
    clear(): void;
}

/** Returns the record in storage; without a storage it records nothing. */
export function pendingStore(storage: Storage | null): PendingStore {
    const read = (): string[] => {
        try {
            const v: unknown = JSON.parse(storage?.getItem(PENDING_KEY) ?? '[]');
            return Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string') : [];
        } catch {
            return [];
        }
    };
    const write = (ids: string[]) => {
        try {
            if (ids.length === 0) {
                storage?.removeItem(PENDING_KEY);
            } else {
                storage?.setItem(PENDING_KEY, JSON.stringify(ids));
            }
        } catch {
            // A storage that the browser refuses keeps no record; the
            // server expires the session after an hour without use.
        }
    };
    return {
        add(id) {
            const ids = read();
            if (!ids.includes(id)) {
                write([...ids, id]);
            }
        },
        remove(id) {
            write(read().filter(x => x !== id));
        },
        list: read,
        clear: () => write([]),
    };
}

/** Returns the sessionStorage of the page, or null when the browser refuses it. */
export function browserSessionStorage(): Storage | null {
    try {
        return window.sessionStorage;
    } catch {
        return null;
    }
}
