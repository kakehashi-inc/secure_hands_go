// What the pages read again for each change notification.
import { api, apiURL, isApiError } from '../api/client';
import { invalidate } from '../api/query';
import { openTabChannel } from './channel';
import { EventHub, type HubEnv, type HubHandlers } from './eventHub';

/**
 * The query keys (src/api/query.ts) that a notification of kind makes stale,
 * 'all' for every key, or [] for none.
 */
export function keysForEvent(kind: string): string[] | 'all' {
    switch (kind) {
        case 'me.changed':
            return ['me'];
        case 'user.changed':
            return ['users'];
        case 'group.changed':
            return ['me', 'groups', 'users'];
        case 'api_key.changed':
            return ['api-keys'];
        case 'settings.changed':
            return ['system/config'];
        case 'file.changed':
            return ['files'];
        case 'request.changed':
            return ['requests', 'me'];
        case 'resync':
            return 'all';
    }
    return [];
}

/** Reads again what a notification of kind changed. */
export function applyEvent(kind: string): void {
    const keys = keysForEvent(kind);
    if (keys === 'all') {
        invalidate();
        return;
    }
    for (const key of keys) {
        invalidate(key);
    }
}

/** The environment of the hub in the browser. */
function browserEnv(): HubEnv {
    const locks = window.isSecureContext && 'locks' in navigator ? navigator.locks : null;
    return {
        url: apiURL('/events'),
        createEventSource: url => new EventSource(url, { withCredentials: false }),
        createChannel: openTabChannel,
        locks,
        visible: () => document.visibilityState === 'visible',
        onVisibilityChange(listener) {
            document.addEventListener('visibilitychange', listener);
            return () => document.removeEventListener('visibilitychange', listener);
        },
        async checkSession() {
            try {
                await api('/me', { anonymous: true });
                return 'valid';
            } catch (e) {
                return isApiError(e, 'unauthenticated') ? 'ended' : 'unknown';
            }
        },
        setTimeout: (fn, ms) => window.setTimeout(fn, ms),
        clearTimeout: id => window.clearTimeout(id),
    };
}

/**
 * Starts the change notifications of the signed-in pages: the shown reads
 * follow the notifications, every new stream reads everything again, and
 * the end of the session (session.revoked, a logout in another tab, a
 * stream refused for the session) calls ended. It returns the function
 * that stops them.
 */
export function startNotifications(ended: () => void): () => void {
    const handlers: HubHandlers = {
        event(kind) {
            if (kind === 'session.revoked') {
                ended();
                return;
            }
            applyEvent(kind);
        },
        connected: () => invalidate(),
        ended,
    };
    const hub = new EventHub(browserEnv(), handlers);
    hub.start();
    return () => hub.stop();
}
