import { createContext, useContext } from 'react';
import { api, setCsrfToken } from '../api/client';
import { clearQueries } from '../api/query';
import type { Me, Permission, Theme } from '../api/types';
import { BASE_PATH } from '../basePath';
import { openTabChannel, type TabMessage } from '../events/channel';
import { readMeta } from '../meta';

/** The prefix of every localStorage key of the site. */
export const STORAGE_PREFIX = 'secure_hands.';

/** The signed-in user of the pages after login. */
export const MeContext = createContext<Me | null>(null);

/** Returns the signed-in user; only for components under the session gate. */
export function useMe(): Me {
    const me = useContext(MeContext);
    if (me === null) {
        throw new Error('useMe outside the session gate');
    }
    return me;
}

/** Reports whether me is an administrator. */
export function isAdmin(me: Pick<Me, 'role'>): boolean {
    return me.role === 'admin';
}

/** Reports whether me holds permission (administrators hold every one). */
export function hasPermission(me: Pick<Me, 'role' | 'effective_permissions'>, permission: Permission): boolean {
    return isAdmin(me) || me.effective_permissions.includes(permission);
}

/** Reads GET /me and keeps its CSRF token for the requests that change state. */
export async function fetchMe(): Promise<Me> {
    const me = await api<Me>('/me');
    setCsrfToken(me.csrf_token ?? null);
    return me;
}

/**
 * Shows the pages in theme: it sets <meta name="sh-theme"> and lets
 * boot/theme.js apply it (auto follows the OS). Nothing is stored in the
 * browser.
 */
export function applyTheme(theme: Theme): void {
    let meta = document.querySelector<HTMLMetaElement>('meta[name="sh-theme"]');
    if (meta === null) {
        meta = document.createElement('meta');
        meta.name = 'sh-theme';
        document.head.append(meta);
    }
    if (meta.content !== theme) {
        meta.content = theme;
        document.dispatchEvent(new Event('sh-theme'));
    }
}

/** Reports whether the server put the theme of the user in the page. */
export function pageHasTheme(): boolean {
    return readMeta('sh-theme') !== null;
}

/** Removes every localStorage value of the site. */
export function clearStoredValues(): void {
    try {
        for (const key of Object.keys(localStorage)) {
            if (key.startsWith(STORAGE_PREFIX)) {
                localStorage.removeItem(key);
            }
        }
    } catch {
        // Storage that the browser refuses holds nothing of the site.
    }
}

let ended = false;

/**
 * Ends the session in this tab: forgets the values of the session and loads
 * the login page (with next when given). notifyTabs tells the other tabs to
 * do the same.
 */
export function endSession(opts: { notifyTabs?: boolean; next?: string } = {}): void {
    if (ended) {
        return;
    }
    ended = true;
    if (opts.notifyTabs) {
        const channel = openTabChannel();
        channel?.postMessage({ type: 'logout' } satisfies TabMessage);
        channel?.close();
    }
    clearStoredValues();
    clearQueries();
    setCsrfToken(null);
    location.replace(opts.next ?? `${BASE_PATH}/login`);
}

/**
 * Logs out: removes the session on the server, then ends it in every tab.
 * It never rejects: the session ends in the browser also when the request
 * fails or the page leaves before the answer (such as on the notification
 * that the session ended).
 */
export async function logout(): Promise<void> {
    try {
        await api('/auth/logout', { method: 'POST', anonymous: true });
    } catch {
        // Nothing is left to report once the session ends below.
    } finally {
        endSession({ notifyTabs: true });
    }
}
