import { BASE_PATH } from '../basePath';

/** The longest next value that is followed. */
const MAX_NEXT = 2048;

/** Paths under the base path that a login never returns to. */
const EXCLUDED = /^\/(?:api\/|s\/|dl\/|i\/|r\/|_sw\/|branding\/|password\/|login)/;

/** The page that opens after login when next is absent or refused. */
export function defaultAfterLogin(base: string = BASE_PATH): string {
    return `${base}/files`;
}

/**
 * Returns the path and query of next (the "next" of /login?next=) when it
 * is a page of this site to return to after login, or null. It must be at
 * most 2,048 characters without control characters and "\", start with "/"
 * but not "//", stay on origin under the base path, and not be an API path,
 * a public page, a download, a Service Worker, a branding file, a password
 * page or the login page. The fragment is dropped.
 */
export function safeNextPath(next: string | null, origin: string, base: string = BASE_PATH): string | null {
    // eslint-disable-next-line no-control-regex
    if (next === null || next.length > MAX_NEXT || /[\u0000-\u001f\u007f\\]/.test(next)) {
        return null;
    }
    if (!next.startsWith('/') || next.startsWith('//')) {
        return null;
    }
    let url: URL;
    try {
        url = new URL(next, origin);
    } catch {
        return null;
    }
    if (url.origin !== origin) {
        return null;
    }
    const path = url.pathname;
    if (path !== base && !path.startsWith(`${base}/`)) {
        return null;
    }
    const rest = path.substring(base.length);
    if (EXCLUDED.test(rest)) {
        return null;
    }
    return path + url.search;
}

/** Returns the login page with next set to the path and query of the page at location. */
export function loginPath(location: { pathname: string; search: string }, base: string = BASE_PATH): string {
    return `${base}/login?next=${encodeURIComponent(location.pathname + location.search)}`;
}
