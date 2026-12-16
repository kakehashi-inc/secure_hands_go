import { useCallback, useEffect, useRef, useState } from 'react';

/** The state of a read that runs only when asked. */
export interface ManualQuery<T> {
    data: T | undefined;
    error: unknown;
    /** True while a read is under way, also when data is already shown. */
    loading: boolean;
    /** Reads again now. */
    reload: () => void;
}

interface Answer<T> {
    data: T | undefined;
    error: unknown;
    /** The read (key and generation) that the answer belongs to. */
    of: string;
}

/**
 * Reads with fetcher when the component mounts, when key changes and when
 * reload is called, and at no other time: change notifications and the
 * other pages do not read it again, and nothing is cached. A read that a
 * newer one replaces, or that is still running when the component goes, is
 * aborted and its answer ignored. The last answer stays shown while the
 * next read runs.
 */
export function useManualQuery<T>(key: string, fetcher: (signal: AbortSignal) => Promise<T>): ManualQuery<T> {
    const [generation, setGeneration] = useState(0);
    const [answer, setAnswer] = useState<Answer<T>>({ data: undefined, error: undefined, of: '' });
    const read = `${generation}\n${key}`;
    // The newest fetcher, for the read that key and reload start.
    const fetcherRef = useRef(fetcher);
    useEffect(() => {
        fetcherRef.current = fetcher;
    });
    useEffect(() => {
        const controller = new AbortController();
        fetcherRef.current(controller.signal).then(
            data => {
                if (!controller.signal.aborted) {
                    setAnswer({ data, error: undefined, of: read });
                }
            },
            (error: unknown) => {
                if (!controller.signal.aborted) {
                    setAnswer(a => ({ data: a.data, error, of: read }));
                }
            }
        );
        return () => controller.abort();
    }, [read]);
    const reload = useCallback(() => setGeneration(g => g + 1), []);
    return { data: answer.data, error: answer.error, loading: answer.of !== read, reload };
}
