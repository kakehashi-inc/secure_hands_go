// The file key in the #k= part of the address of a download page. It is
// moved into history.state as soon as the page loads, so the address bar,
// new tabs and copied addresses no longer carry it, while a reload, back
// and forward in the same tab still find it. It is never written to any
// storage or log.
import { parseLinkKey } from '../crypto/envelope';
import type { Bytes } from '../crypto/bytes';

/** The member of history.state that holds the #k= value. */
export const LINK_KEY_STATE = 'shK';

/** The browser objects that the link key moves between. */
export interface LinkKeyEnv {
    location: Pick<Location, 'pathname' | 'search' | 'hash'>;
    history: Pick<History, 'state' | 'replaceState'>;
}

/** Reports whether pathname (with the base path) is a download page. */
function isSharePath(pathname: string, basePath: string): boolean {
    if (!pathname.startsWith(`${basePath}/s/`)) {
        return false;
    }
    return /^\/s\/[^/]+\/?$/.test(pathname.slice(basePath.length));
}

/** The event that watchLinkKey dispatches on the window after it moved a new key into history.state. */
export const LINK_KEY_EVENT = 'sh-link-key';

/**
 * Moves the #k= part of the address of a download page into
 * history.state.shK and replaces the address with its path and query. Other
 * pages and other fragments are left alone. Returns whether it moved a key.
 */
export function captureLinkKey(env: LinkKeyEnv, basePath: string): boolean {
    const { location, history } = env;
    if (!location.hash.startsWith('#k') || !isSharePath(location.pathname, basePath)) {
        return false;
    }
    const value = location.hash.startsWith('#k=') ? location.hash.slice(3) : '';
    const state: unknown = history.state;
    const base = typeof state === 'object' && state !== null ? state : {};
    history.replaceState({ ...base, [LINK_KEY_STATE]: value }, '', location.pathname + location.search);
    return true;
}

/**
 * Captures the key of the address now and after each change of the
 * fragment that does not reload the page (a link with another #k= opened
 * in the same tab), and dispatches LINK_KEY_EVENT after each later capture.
 */
export function watchLinkKey(
    env: LinkKeyEnv & Pick<Window, 'addEventListener' | 'dispatchEvent'>,
    basePath: string
): void {
    captureLinkKey(env, basePath);
    env.addEventListener('hashchange', () => {
        if (captureLinkKey(env, basePath)) {
            env.dispatchEvent(new Event(LINK_KEY_EVENT));
        }
    });
}

/** The file key of the page, or why there is none. */
export type LinkKeyResult = { key: Bytes } | { problem: 'missing' | 'malformed' };

/** Returns the file key that captureLinkKey kept in history.state. */
export function readLinkKey(history: Pick<History, 'state'>): LinkKeyResult {
    const state: unknown = history.state;
    const value =
        typeof state === 'object' && state !== null ? (state as Record<string, unknown>)[LINK_KEY_STATE] : undefined;
    if (typeof value !== 'string' || value === '') {
        return { problem: 'missing' };
    }
    try {
        return { key: parseLinkKey(value) };
    } catch {
        return { problem: 'malformed' };
    }
}

/** Returns the share URL of a file with its file key in the #k= part. */
export function linkWithKey(shareUrl: string, linkKey: string): string {
    return `${shareUrl.replace(/#.*$/, '')}#k=${linkKey}`;
}
