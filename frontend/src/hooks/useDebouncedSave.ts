import { useEffect, useRef, useState } from 'react';

/** How long a typed value waits before it is saved, in milliseconds. */
export const SAVE_DELAY_MS = 500;

/**
 * Edits a saved value: the returned value is the edit, or saved while
 * nothing is being edited. An edit that passes valid is committed after
 * delay; when the commit ends (also when it fails) the value returns to
 * saved, unless it was edited again meanwhile.
 */
export function useDebouncedSave<T>(
    saved: T,
    commit: (value: T) => Promise<unknown>,
    valid: (value: T) => boolean = () => true,
    delay: number = SAVE_DELAY_MS
): [T, (value: T) => void] {
    const [draft, setDraft] = useState<{ value: T } | null>(null);
    const latest = useRef({ commit, valid });
    useEffect(() => {
        latest.current = { commit, valid };
    });
    useEffect(() => {
        if (draft === null || !latest.current.valid(draft.value)) {
            return;
        }
        const id = window.setTimeout(() => {
            void latest.current.commit(draft.value).finally(() => setDraft(d => (d === draft ? null : d)));
        }, delay);
        return () => window.clearTimeout(id);
    }, [draft, delay]);
    return [draft === null ? saved : draft.value, value => setDraft({ value })];
}
