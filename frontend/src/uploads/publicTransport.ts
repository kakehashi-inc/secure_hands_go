// The upload API of the upload page of a file request link: the sessions
// are created for the link and then reached with their own upload token.
import { apiFetch } from '../api/client';
import type { MyFile, PublicUploadCreate, UploadCreated, UploadSession } from '../api/types';
import type { CreateBody, UploadTransport } from './queue';
import { COMPLETE_TIMEOUT_MS, contentDigest } from './transport';

/** The header that carries the upload token of a public upload session. */
const UPLOAD_TOKEN_HEADER = 'X-SH-Upload-Token';

/** The headers of the file request link that a request of the upload page sends. */
export interface LinkHeaders {
    /** Returns the headers that authorize a request for the link (the acceptance token). */
    headers(): Record<string, string>;
    /** Takes the answer headers of a request for the link (a renewed acceptance token). */
    answered(headers: Headers): void;
}

/** Returns the body of a public session from the body the queue builds. */
export function publicCreateBody(body: CreateBody): PublicUploadCreate {
    const out: PublicUploadCreate = { name: body.name, size: body.size };
    if (body.e2e !== undefined) {
        out.e2e = body.e2e;
    }
    if (body.content_type !== undefined) {
        out.content_type = body.content_type;
    }
    if (body.comment !== undefined && body.comment !== '') {
        out.comment = body.comment;
    }
    return out;
}

/**
 * Returns the transport of the uploads through the link with token. The
 * upload tokens of the sessions stay in memory only, so the sessions of a
 * page that went away expire on the server.
 */
export function publicTransport(token: string, link: LinkHeaders): UploadTransport<MyFile> {
    const tokens = new Map<string, string>();
    const base = '/public/uploads/';
    const auth = (id: string): Record<string, string> => {
        const value = tokens.get(id);
        return value === undefined ? {} : { [UPLOAD_TOKEN_HEADER]: value };
    };
    return {
        async create(body) {
            const res = await apiFetch<UploadCreated>(`/public/requests/${encodeURIComponent(token)}/uploads`, {
                method: 'POST',
                body: publicCreateBody(body),
                headers: link.headers(),
                anonymous: true,
            });
            link.answered(res.headers);
            if (res.data.upload_token !== undefined) {
                tokens.set(res.data.id, res.data.upload_token);
            }
            return res.data;
        },
        async putChunk(id, index, body, signal) {
            const digest = await contentDigest(body);
            await apiFetch(`${base}${encodeURIComponent(id)}/chunks/${index}`, {
                method: 'PUT',
                rawBody: body,
                headers: digest === null ? auth(id) : { ...auth(id), 'Content-Digest': digest },
                anonymous: true,
                signal,
            });
        },
        async complete(id) {
            const res = await apiFetch<MyFile>(`${base}${encodeURIComponent(id)}/complete`, {
                method: 'POST',
                headers: auth(id),
                anonymous: true,
                signal: AbortSignal.timeout(COMPLETE_TIMEOUT_MS),
            });
            tokens.delete(id);
            return res.data;
        },
        async get(id) {
            return (
                await apiFetch<UploadSession>(`${base}${encodeURIComponent(id)}`, {
                    headers: auth(id),
                    anonymous: true,
                })
            ).data;
        },
        async abort(id, keepalive) {
            const headers = auth(id);
            tokens.delete(id);
            await apiFetch(`${base}${encodeURIComponent(id)}`, {
                method: 'DELETE',
                headers,
                keepalive,
                anonymous: true,
            });
        },
    };
}
