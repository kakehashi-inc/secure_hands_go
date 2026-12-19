import { useEffect, useRef, useState } from 'react';

/** How long a typed value waits before it is saved, in milliseconds. */
export const SAVE_DELAY_MS = 500;

/**
 * Edits a saved value: the returned value is the edit, or saved while
 * nothing is being edited. An edit that passes valid is committed after
 * delay, or at once when the component goes away; when the commit ends
 * (also when it fails) the value returns to saved, unless it was edited
 * again meanwhile.
 */
export function useDebouncedSave<T>(
    saved: T,
    commit: (value: T) => Promise<unknown>,
    valid: (value: T) => boolean = () => true,
    delay: number = SAVE_DELAY_MS
): [T, (value: T) => void] {
    const [draft, setDraft] = useState<{ value: T } | null>(null);
    const latest = useRef({ commit, valid });
    // The edit that waits to be committed.
    const waiting = useRef<{ value: T } | null>(null);
    useEffect(() => {
        latest.current = { commit, valid };
    });
    // Before the effect below, whose cleanup forgets the edit.
    useEffect(
        () => () => {
            if (waiting.current !== null) {
                void latest.current.commit(waiting.current.value);
            }
        },
        []
    );
    useEffect(() => {
        if (draft === null || !latest.current.valid(draft.value)) {
            return;
        }
        waiting.current = draft;
        const id = window.setTimeout(() => {
            waiting.current = null;
            void latest.current.commit(draft.value).finally(() => setDraft(d => (d === draft ? null : d)));
        }, delay);
        return () => {
            window.clearTimeout(id);
            waiting.current = null;
        };
    }, [draft, delay]);
    return [draft === null ? saved : draft.value, value => setDraft({ value })];
}
