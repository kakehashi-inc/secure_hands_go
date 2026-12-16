import { describe, expect, it } from 'vitest';
import type { UploadCreated } from '../api/types';
import { concatBytes, fromBase64Url, randomBytes, toBase64Url, type Bytes } from '../crypto/bytes';
import { EcdhKeyPair } from '../crypto/ecdh';
import { E2EError, openComment, openFileMeta } from '../crypto/envelope';
import { SHC1_CHUNK_SIZE, Shc1Cipher, shc1StoredSize } from '../crypto/shc1';
import { pendingStore } from '../uploads/pending';
import { UploadQueue, type CreateBody, type UploadTransport } from '../uploads/queue';
import { e2eMimeType, prepareE2EUpload, type PreparedE2E } from './upload';

/** Lets every settled promise run its handlers. */
async function settle(): Promise<void> {
    for (let i = 0; i < 200; i++) {
        await new Promise(r => setTimeout(r, 0));
    }
}

/** A queue whose transport keeps the create body and the chunk bodies. */
function recordingQueue(chunkSize: number) {
    const bodies: CreateBody[] = [];
    const chunks = new Map<number, Bytes>();
    const done: (PreparedE2E | null)[] = [];
    const transport: UploadTransport<{ id: number }> = {
        async create(body): Promise<UploadCreated> {
            bodies.push(body);
            return {
                id: 's1',
                chunk_size: chunkSize,
                chunk_body_size: (chunkSize / SHC1_CHUNK_SIZE) * (SHC1_CHUNK_SIZE + 16),
                chunk_count: Math.max(
                    1,
                    Math.ceil(body.size / ((chunkSize / SHC1_CHUNK_SIZE) * (SHC1_CHUNK_SIZE + 16)))
                ),
                upload_expires_at: '2026-12-16T00:00:00Z',
            };
        },
        async putChunk(_id, index, body) {
            chunks.set(index, new Uint8Array(body));
        },
        complete: async () => ({ id: 7 }),
        get: () => Promise.reject(new Error('unused')),
        abort: async () => undefined,
    };
    const storage = new Map<string, string>();
    const queue = new UploadQueue<{ id: number }>({
        transport,
        pending: pendingStore({
            getItem: k => storage.get(k) ?? null,
            setItem: (k, v) => void storage.set(k, v),
            removeItem: k => void storage.delete(k),
            clear: () => storage.clear(),
            key: () => null,
            length: 0,
        }),
        parallel: () => 2,
        now: () => Date.now(),
        random: () => 0.5,
        setTimeout: (fn, ms) => setTimeout(fn, ms) as unknown as number,
        clearTimeout: id => clearTimeout(id),
        fileDone: (_f, e2e) => done.push(e2e),
    });
    return { queue, bodies, chunks, done };
}

describe('end-to-end uploads', () => {
    it('sends only ciphertext and envelopes that open with the file key', async () => {
        const plain = randomBytes(200_000);
        const file = new File([plain], 'report\u202e.pdf', { type: 'application/pdf' });
        const { queue, bodies, chunks, done } = recordingQueue(2 * SHC1_CHUNK_SIZE);
        queue.add([file], { comment: 'secret note', expires_in: 3600, unlimited_downloads: true }, (f, comment) =>
            prepareE2EUpload(f, null, comment)
        );
        await settle();
        expect(queue.snapshot().rows[0].state).toBe('done');
        const body = bodies[0];
        expect(body.name).toBe('');
        expect(body.content_type).toBeUndefined();
        expect(body.comment).toBeUndefined();
        expect(body.size).toBe(shc1StoredSize(plain.length, SHC1_CHUNK_SIZE));
        expect(body.e2e?.wrapped_key).toBeUndefined();
        const prepared = done[0];
        expect(prepared).not.toBeNull();
        const header = fromBase64Url(body.e2e?.header ?? '');
        const meta = await openFileMeta(prepared!.fileKey, header, fromBase64Url(body.e2e?.meta ?? ''));
        expect(meta).toEqual({ name: 'report.pdf', type: 'application/pdf', size: plain.length });
        expect(await openComment(prepared!.fileKey, header, fromBase64Url(body.e2e?.comment ?? ''))).toBe(
            'secret note'
        );
        const sent = concatBytes(...[...chunks.keys()].sort((a, b) => a - b).map(i => chunks.get(i) as Bytes));
        expect(sent.length).toBe(body.size);
        const cipher = await Shc1Cipher.create(header, prepared!.fileKey);
        expect(await cipher.decrypt(sent)).toEqual(plain);
    });

    it('encrypts an empty file as one final chunk', async () => {
        const { queue, bodies, chunks } = recordingQueue(SHC1_CHUNK_SIZE);
        queue.add([new File([], 'empty.txt')], { no_expiry: true, unlimited_downloads: true }, f =>
            prepareE2EUpload(f, null)
        );
        await settle();
        expect(bodies[0].size).toBe(16);
        expect(chunks.get(0)?.length).toBe(16);
    });

    it('wraps the file key for the public key of a link', async () => {
        const link = await EcdhKeyPair.generate();
        const prepared = await prepareE2EUpload(new File(['x'], 'x.txt'), {
            kind: 'request',
            requestKeyId: 9,
            publicKey: toBase64Url(link.publicKey),
        });
        expect(prepared.fields.request_key_id).toBe(9);
        expect(await link.open('request-file-key', fromBase64Url(prepared.fields.wrapped_key ?? ''))).toEqual(
            prepared.fileKey
        );
        expect(prepared.hasEnvelope).toBe(true);
    });

    it('fails the row when the file cannot be prepared', async () => {
        const { queue, bodies } = recordingQueue(SHC1_CHUNK_SIZE);
        queue.add([new File(['x'], 'x.txt')], { no_expiry: true, unlimited_downloads: true }, () =>
            Promise.reject(new E2EError('too_long'))
        );
        await settle();
        const row = queue.snapshot().rows[0];
        expect(row.state).toBe('failed');
        expect(row.error?.kind).toBe('e2e');
        expect(bodies).toHaveLength(0);
    });

    it('keeps a MIME type that fits and replaces one that does not', () => {
        expect(e2eMimeType('image/png')).toBe('image/png');
        expect(e2eMimeType('')).toBe('application/octet-stream');
        expect(e2eMimeType(`x/${'a'.repeat(300)}`)).toBe('application/octet-stream');
    });
});
