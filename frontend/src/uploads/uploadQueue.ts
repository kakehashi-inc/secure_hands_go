// The one upload queue of the tab and its hooks into the page: it lives as
// long as the page, so uploads go on while the user moves between screens.
import { useEffect, useSyncExternalStore } from 'react';
import { invalidate } from '../api/query';
import { useSystemConfig } from '../api/system';
import { browserSessionStorage, pendingStore } from './pending';
import { UploadQueue, type QueueView } from './queue';
import { sessionTransport } from './transport';

/** The number of chunks sent at once when the site does not say. */
export const DEFAULT_PARALLEL = 3;

let parallel = DEFAULT_PARALLEL;

/** Sets the number of chunks sent at once (1 to 4). */
export function setUploadParallel(n: number): void {
    parallel = Math.min(4, Math.max(1, Math.trunc(n) || DEFAULT_PARALLEL));
}

/**
 * Keeps the number of chunks sent at once at limits.parallel of the site
 * values, which are read again when the settings change.
 */
export function useUploadParallel(): void {
    const n = useSystemConfig().data?.limits.parallel;
    useEffect(() => {
        if (n !== undefined) {
            setUploadParallel(n);
        }
    }, [n]);
}

const pending = pendingStore(browserSessionStorage());

/** The upload queue of the tab. */
export const uploadQueue = new UploadQueue({
    transport: sessionTransport,
    pending,
    parallel: () => parallel,
    now: () => Date.now(),
    random: Math.random,
    setTimeout: (fn, ms) => window.setTimeout(fn, ms),
    clearTimeout: id => window.clearTimeout(id),
    fileDone() {
        invalidate('files');
        invalidate('me');
    },
});

/** Returns the upload queue as the screens show it and keeps it up to date. */
export function useUploadQueue(): QueueView {
    return useSyncExternalStore(
        l => uploadQueue.subscribe(l),
        () => uploadQueue.snapshot()
    );
}

let started = false;

/**
 * Starts the page hooks of the queue once: it cancels the upload sessions
 * that an earlier page of the tab left open, cancels the unfinished ones
 * when the page goes away (pagehide, with requests that outlive the page),
 * and asks before leaving while uploads are unfinished.
 */
export function startUploadPageHooks(): void {
    if (started) {
        return;
    }
    started = true;
    const left = pending.list();
    pending.clear();
    for (const id of left) {
        void sessionTransport.abort(id, false).catch(() => {});
    }
    window.addEventListener('pagehide', () => uploadQueue.abandon());
    window.addEventListener('beforeunload', e => {
        if (uploadQueue.snapshot().active) {
            e.preventDefault();
        }
    });
}

let panelOpen = true;
const panelListeners = new Set<() => void>();

/** Opens (expands) or minimizes the panel of the upload queue. */
export function setQueuePanelOpen(open: boolean): void {
    panelOpen = open;
    for (const l of panelListeners) {
        l();
    }
}

/** Reports whether the panel of the upload queue is expanded. */
export function useQueuePanelOpen(): boolean {
    return useSyncExternalStore(
        l => {
            panelListeners.add(l);
            return () => panelListeners.delete(l);
        },
        () => panelOpen
    );
}
