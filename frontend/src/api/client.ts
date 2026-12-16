import { sitePath } from '../basePath';
import type { ErrorParams } from './types';

const BASE = sitePath('/api/v1');

/** The header that carries the CSRF token of the session. */
const CSRF_HEADER = 'X-CSRF-Token';

/**
 * An error answer of the API (its code, such as "validation_failed", and
 * params), or status 0 with code "network" when the server could not be
 * reached, or code "bad_response" when the answer was not the JSON error.
 */
export class ApiError extends Error {
    status: number;
    code: string;
    params: ErrorParams;
    /** Seconds of Retry-After, or null. */
    retryAfter: number | null;

    constructor(status: number, code: string, params: ErrorParams = {}, retryAfter: number | null = null) {
        super(code);
        this.name = 'ApiError';
        this.status = status;
        this.code = code;
        this.params = params;
        this.retryAfter = retryAfter;
    }
}

/** Reports whether e is an ApiError with code. */
export function isApiError(e: unknown, code?: string): e is ApiError {
    return e instanceof ApiError && (code === undefined || e.code === code);
}

/** Values of the query string; undefined, null and '' are left out. */
export type Query = Record<string, string | number | boolean | null | undefined>;

/** Options of one API request. */
export interface RequestOptions {
    method?: 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE';
    query?: Query;
    /** The JSON body. */
    body?: unknown;
    /** A body sent as it is (with contentType) instead of JSON. */
    rawBody?: BodyInit;
    /** The Content-Type of rawBody. */
    contentType?: string;
    /** More request headers. */
    headers?: Record<string, string>;
    /** Lets the request outlive the page (fetch keepalive). */
    keepalive?: boolean;
    /** The ETag for If-Match. */
    ifMatch?: string | null;
    /**
     * The request is not part of the signed-in pages: a 401 does not end the
     * session of the page, and the other session hooks do not run.
     */
    anonymous?: boolean;
    signal?: AbortSignal;
}

/** A decoded answer with its ETag and headers. */
export interface ApiResponse<T> {
    data: T;
    etag: string | null;
    headers: Headers;
}

/** What the signed-in pages do when the API reports a state of the session. */
export interface SessionHooks {
    /** Asks the user to re-authenticate; resolves to true when it succeeded. */
    reauth?: () => Promise<boolean>;
    /** Reads the CSRF token again; resolves to true when it has a new one. */
    refreshCsrf?: () => Promise<boolean>;
    /** The session ended (401). */
    unauthenticated?: () => void;
    /** The user must change the password first (403 password_change_required). */
    passwordChange?: () => void;
    /** The user must enable two-factor authentication first (403 totp_enrollment_required). */
    totpEnrollment?: () => void;
}

let csrfToken: string | null = null;
let hooks: SessionHooks = {};

/** Sets the CSRF token that requests changing state send. */
export function setCsrfToken(token: string | null): void {
    csrfToken = token;
}

/** Sets the session hooks of the signed-in pages; {} removes them. */
export function setSessionHooks(h: SessionHooks): void {
    hooks = h;
}

/** Returns path under /api/v1 with the query string of query. */
export function apiPath(path: string, query?: Query): string {
    const params = new URLSearchParams();
    for (const [k, v] of Object.entries(query ?? {})) {
        if (v !== undefined && v !== null && v !== '') {
            params.append(k, String(v));
        }
    }
    const qs = String(params);
    return qs === '' ? path : `${path}?${qs}`;
}

/** Returns the URL of an API path for links and EventSource. */
export function apiURL(path: string): string {
    return BASE + path;
}

/** Reads the error answer of res. */
export async function readError(res: Response): Promise<ApiError> {
    const retry = res.headers.get('Retry-After');
    const retryAfter = retry !== null && /^\d+$/.test(retry) ? Number(retry) : null;
    try {
        const body: unknown = await res.json();
        const err = (body as { error?: { code?: unknown; params?: unknown } } | null)?.error;
        if (err && typeof err.code === 'string') {
            const params = err.params && typeof err.params === 'object' ? (err.params as ErrorParams) : {};
            return new ApiError(res.status, err.code, params, retryAfter);
        }
    } catch {
        // Not JSON: an answer of a proxy or of the network.
    }
    return new ApiError(res.status, 'bad_response', {}, retryAfter);
}

async function send(path: string, opts: RequestOptions): Promise<Response> {
    const method = opts.method ?? 'GET';
    const headers: Record<string, string> = { ...opts.headers };
    if (opts.rawBody !== undefined) {
        headers['Content-Type'] = opts.contentType ?? 'application/octet-stream';
    } else if (opts.body !== undefined) {
        headers['Content-Type'] = 'application/json';
    }
    if (method !== 'GET' && csrfToken !== null) {
        headers[CSRF_HEADER] = csrfToken;
    }
    if (opts.ifMatch) {
        headers['If-Match'] = opts.ifMatch;
    }
    try {
        return await fetch(BASE + apiPath(path, opts.query), {
            method,
            headers,
            body: opts.rawBody ?? (opts.body === undefined ? undefined : JSON.stringify(opts.body)),
            credentials: 'same-origin',
            cache: 'no-store',
            keepalive: opts.keepalive,
            signal: opts.signal,
        });
    } catch (e) {
        if (e instanceof DOMException && (e.name === 'AbortError' || e.name === 'TimeoutError')) {
            throw e;
        }
        throw new ApiError(0, 'network');
    }
}

/**
 * Sends a request to the JSON API and returns the decoded body (undefined
 * for 204), the ETag and the headers. On the signed-in pages a 403 csrf_failed reads the
 * CSRF token again and a 403 reauth_required asks for the re-authentication,
 * and either sends the request once more; a 401, a 403
 * password_change_required and a 403 totp_enrollment_required run their
 * hooks. Any other error answer is thrown as ApiError.
 */
export async function apiFetch<T>(path: string, opts: RequestOptions = {}): Promise<ApiResponse<T>> {
    let res = await send(path, opts);
    if (!res.ok && !opts.anonymous) {
        const err = await readError(res);
        let retry = false;
        if (err.code === 'csrf_failed' && hooks.refreshCsrf) {
            retry = await hooks.refreshCsrf();
        } else if (err.code === 'reauth_required' && hooks.reauth) {
            retry = await hooks.reauth();
        }
        if (!retry) {
            if (err.code === 'unauthenticated') {
                hooks.unauthenticated?.();
            } else if (err.code === 'password_change_required') {
                hooks.passwordChange?.();
            } else if (err.code === 'totp_enrollment_required') {
                hooks.totpEnrollment?.();
            }
            throw err;
        }
        res = await send(path, opts);
    }
    if (!res.ok) {
        const err = await readError(res);
        if (!opts.anonymous && err.code === 'unauthenticated') {
            hooks.unauthenticated?.();
        }
        throw err;
    }
    const etag = res.headers.get('ETag');
    if (res.status === 204) {
        return { data: undefined as T, etag, headers: res.headers };
    }
    try {
        return { data: (await res.json()) as T, etag, headers: res.headers };
    } catch {
        throw new ApiError(res.status, 'bad_response');
    }
}

/** Sends a request like apiFetch and returns only the decoded body. */
export async function api<T>(path: string, opts: RequestOptions = {}): Promise<T> {
    return (await apiFetch<T>(path, opts)).data;
}
