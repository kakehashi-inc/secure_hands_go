import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ApiError, api, apiFetch, apiPath, isApiError, setCsrfToken, setSessionHooks } from './client';

interface Sent {
    url: string;
    method: string;
    headers: Record<string, string>;
    body: unknown;
}

let sent: Sent[];
let answers: (Response | Error)[];

function json(status: number, body: unknown, headers: Record<string, string> = {}): Response {
    return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json', ...headers } });
}

function failure(status: number, code: string, params: object = {}, headers: Record<string, string> = {}): Response {
    return json(status, { error: { code, message: code, params } }, headers);
}

beforeEach(() => {
    sent = [];
    answers = [];
    setCsrfToken(null);
    setSessionHooks({});
    vi.stubGlobal('fetch', (url: string, init: RequestInit) => {
        sent.push({
            url,
            method: String(init.method),
            headers: init.headers as Record<string, string>,
            body: init.body === undefined ? undefined : JSON.parse(String(init.body)),
        });
        const next = answers.shift();
        if (next === undefined) {
            throw new Error('no answer');
        }
        return next instanceof Error ? Promise.reject(next) : Promise.resolve(next);
    });
});

afterEach(() => {
    vi.unstubAllGlobals();
});

describe('apiPath', () => {
    it('adds the query and leaves out empty values', () => {
        expect(apiPath('/users')).toBe('/users');
        expect(apiPath('/users', { q: 'a b', deleted: true, cursor: undefined, limit: 50, x: null, y: '' })).toBe(
            '/users?q=a+b&deleted=true&limit=50'
        );
    });
});

describe('apiFetch', () => {
    it('returns the body and the ETag', async () => {
        answers.push(json(200, { id: 1 }, { ETag: '"3"' }));
        expect(await apiFetch('/users/1')).toMatchObject({ data: { id: 1 }, etag: '"3"' });
        expect(sent[0].url).toBe('/api/v1/users/1');
        expect(sent[0].method).toBe('GET');
    });

    it('returns undefined for 204', async () => {
        answers.push(new Response(null, { status: 204 }));
        expect(await api('/me/sessions/2', { method: 'DELETE' })).toBeUndefined();
    });

    it('sends the CSRF token, the body and If-Match on changes only', async () => {
        setCsrfToken('tok');
        answers.push(json(200, {}), json(200, {}));
        await api('/me');
        await api('/me', { method: 'PATCH', body: { theme: 'dark' }, ifMatch: '"1"' });
        expect(sent[0].headers['X-CSRF-Token']).toBeUndefined();
        expect(sent[1].headers).toEqual({
            'Content-Type': 'application/json',
            'X-CSRF-Token': 'tok',
            'If-Match': '"1"',
        });
        expect(sent[1].body).toEqual({ theme: 'dark' });
    });

    it('throws the code, the params and Retry-After of an error', async () => {
        answers.push(failure(429, 'rate_limited', { retry_after: 120 }, { 'Retry-After': '120' }));
        const err = await api('/auth/login', { method: 'POST', anonymous: true }).catch((e: unknown) => e);
        expect(isApiError(err, 'rate_limited')).toBe(true);
        expect(err).toMatchObject({ status: 429, params: { retry_after: 120 }, retryAfter: 120 });
    });

    it('reports a network failure and an answer that is not the JSON error', async () => {
        answers.push(new TypeError('failed'), new Response('<html>', { status: 502 }));
        await expect(api('/me')).rejects.toMatchObject({ status: 0, code: 'network' });
        await expect(api('/me')).rejects.toMatchObject({ status: 502, code: 'bad_response' });
    });

    it('reads the CSRF token again once and repeats the request', async () => {
        setCsrfToken('old');
        const refreshCsrf = vi.fn(() => {
            setCsrfToken('new');
            return Promise.resolve(true);
        });
        setSessionHooks({ refreshCsrf });
        answers.push(failure(403, 'csrf_failed'), json(200, { ok: true }));
        expect(await api('/me', { method: 'PATCH', body: {} })).toEqual({ ok: true });
        expect(refreshCsrf).toHaveBeenCalledTimes(1);
        expect(sent.map(s => s.headers['X-CSRF-Token'])).toEqual(['old', 'new']);
    });

    it('asks for the re-authentication and repeats the request after it', async () => {
        const reauth = vi.fn(() => Promise.resolve(true));
        setSessionHooks({ reauth });
        answers.push(failure(403, 'reauth_required'), json(201, { id: 5 }));
        expect(await api('/users', { method: 'POST', body: { email: 'a@example.com' } })).toEqual({ id: 5 });
        expect(sent).toHaveLength(2);
        expect(sent[1].body).toEqual({ email: 'a@example.com' });
    });

    it('throws reauth_required when the user gives up the re-authentication', async () => {
        setSessionHooks({ reauth: () => Promise.resolve(false) });
        answers.push(failure(403, 'reauth_required'));
        await expect(api('/users', { method: 'POST' })).rejects.toMatchObject({ code: 'reauth_required' });
        expect(sent).toHaveLength(1);
    });

    it('runs the hooks of an ended session, a required password change and a required enrollment', async () => {
        const unauthenticated = vi.fn();
        const passwordChange = vi.fn();
        const totpEnrollment = vi.fn();
        setSessionHooks({ unauthenticated, passwordChange, totpEnrollment });
        answers.push(
            failure(401, 'unauthenticated'),
            failure(403, 'password_change_required'),
            failure(403, 'totp_enrollment_required')
        );
        await expect(api('/me')).rejects.toBeInstanceOf(ApiError);
        await expect(api('/api-keys')).rejects.toMatchObject({ code: 'password_change_required' });
        await expect(api('/files')).rejects.toMatchObject({ code: 'totp_enrollment_required' });
        expect(unauthenticated).toHaveBeenCalledTimes(1);
        expect(passwordChange).toHaveBeenCalledTimes(1);
        expect(totpEnrollment).toHaveBeenCalledTimes(1);
    });

    it('runs no hook for an anonymous request', async () => {
        const unauthenticated = vi.fn();
        const reauth = vi.fn(() => Promise.resolve(true));
        setSessionHooks({ unauthenticated, reauth });
        answers.push(failure(401, 'unauthenticated'), failure(403, 'reauth_required'));
        await expect(api('/me', { anonymous: true })).rejects.toMatchObject({ code: 'unauthenticated' });
        await expect(api('/x', { method: 'POST', anonymous: true })).rejects.toMatchObject({ code: 'reauth_required' });
        expect(unauthenticated).not.toHaveBeenCalled();
        expect(reauth).not.toHaveBeenCalled();
    });

    it('runs the hook of an ended session when the repeated request finds it', async () => {
        const unauthenticated = vi.fn();
        setSessionHooks({ unauthenticated, refreshCsrf: () => Promise.resolve(true) });
        answers.push(failure(403, 'csrf_failed'), failure(401, 'unauthenticated'));
        await expect(api('/me', { method: 'PATCH' })).rejects.toMatchObject({ code: 'unauthenticated' });
        expect(unauthenticated).toHaveBeenCalledTimes(1);
    });
});
