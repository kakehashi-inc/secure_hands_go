// The upload API of the signed-in pages for the upload queue.
import { api, apiFetch } from '../api/client';
import type { FileItem, UploadCreate, UploadCreated, UploadSession } from '../api/types';
import type { UploadTransport } from './queue';

/** How long the completion of an upload is waited for, in milliseconds. */
export const COMPLETE_TIMEOUT_MS = 130_000;

/** Returns the Content-Digest of body ("sha-256=:<base64>:"), or null without Web Crypto. */
export async function contentDigest(body: ArrayBuffer): Promise<string | null> {
    const subtle = globalThis.crypto?.subtle;
    if (subtle === undefined) {
        return null;
    }
    const hash = new Uint8Array(await subtle.digest('SHA-256', body));
    let binary = '';
    for (const b of hash) {
        binary += String.fromCharCode(b);
    }
    return `sha-256=:${btoa(binary)}:`;
}

/** The upload requests of the signed-in user (/api/v1/uploads). */
export const sessionTransport: UploadTransport = {
    create: (body: UploadCreate) => api<UploadCreated>('/uploads', { method: 'POST', body }),
    async putChunk(id, index, body, signal) {
        const digest = await contentDigest(body);
        await apiFetch(`/uploads/${encodeURIComponent(id)}/chunks/${index}`, {
            method: 'PUT',
            rawBody: body,
            headers: digest === null ? {} : { 'Content-Digest': digest },
            signal,
        });
    },
    complete: id =>
        api<FileItem>(`/uploads/${encodeURIComponent(id)}/complete`, {
            method: 'POST',
            signal: AbortSignal.timeout(COMPLETE_TIMEOUT_MS),
        }),
    get: id => api<UploadSession>(`/uploads/${encodeURIComponent(id)}`),
    async abort(id, keepalive) {
        await apiFetch(`/uploads/${encodeURIComponent(id)}`, { method: 'DELETE', keepalive, anonymous: true });
    },
};
