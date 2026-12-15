import { useSyncExternalStore } from 'react';

/** How often relative times are brought up to date, in milliseconds. */
export const NOW_INTERVAL_MS = 60_000;

let now = Date.now();
const listeners = new Set<() => void>();
let timer: number | null = null;

function tick(): void {
    now = Date.now();
    for (const l of listeners) {
        l();
    }
}

function onVisibility(): void {
    if (document.visibilityState === 'visible') {
        tick();
        start();
    } else {
        stop();
    }
}

function start(): void {
    if (timer === null && document.visibilityState === 'visible') {
        timer = window.setInterval(tick, NOW_INTERVAL_MS);
    }
}

function stop(): void {
    if (timer !== null) {
        window.clearInterval(timer);
        timer = null;
    }
}

function subscribe(listener: () => void): () => void {
    if (listeners.size === 0) {
        now = Date.now();
        document.addEventListener('visibilitychange', onVisibility);
        start();
    }
    listeners.add(listener);
    return () => {
        listeners.delete(listener);
        if (listeners.size === 0) {
            stop();
            document.removeEventListener('visibilitychange', onVisibility);
        }
    };
}

/**
 * Returns the current time in milliseconds from one timer shared by every
 * component: it moves every 60 seconds, stops while the tab is hidden and
 * moves at once when the tab is shown again.
 */
export function useNow(): number {
    return useSyncExternalStore(subscribe, () => now);
}
