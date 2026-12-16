// Saving a decrypted end-to-end file. The page fetches the ciphertext,
// decrypts it as it arrives and hands the plaintext to File System Access
// where the browser has it and the verification allows it, else to the
// download Service Worker where allowed, else to a Blob of at most
// e2e.blob_fallback_max_bytes. A failure never leaves a file that looks
// complete: the writable file is aborted and the worker's stream errors.
import { ApiError, readError } from '../api/client';
import type { Bytes } from '../crypto/bytes';
import { saveSupport, type SaveSupport } from '../crypto/saveSupport';
import { SHC1_CHUNK_SIZE, Shc1Cipher, Shc1Error, shc1StoredSize, type FileKey } from '../crypto/shc1';
import { registerDownloadWorker, saveThroughWorker, type ChunkSource } from '../sw/downloadWorker';

/** How a decrypted file is saved. */
export type SaveMethod = 'fileSystem' | 'serviceWorker' | 'blob';

/** What the choice of the save method reads from the browser and the site. */
export interface SaveEnv {
    support: SaveSupport;
    /** window.showSaveFilePicker exists. */
    hasPicker: boolean;
    /** The page may register the download Service Worker: a secure context, navigator.serviceWorker and an https site. */
    workerAllowed: boolean;
}

/** Returns the save method of env in the order File System Access, Service Worker, Blob. */
export function chooseSaveMethod(env: SaveEnv): SaveMethod {
    if (env.hasPicker && env.support.fileSystemAccess) {
        return 'fileSystem';
    }
    if (env.workerAllowed && env.support.serviceWorker) {
        return 'serviceWorker';
    }
    return 'blob';
}

/** Reports whether the browser can decrypt end-to-end files: Web Crypto in a secure context. */
export function e2eCryptoAvailable(): boolean {
    return globalThis.isSecureContext === true && globalThis.crypto?.subtle !== undefined;
}

/** Returns the save environment of this browser; the worker is allowed only on an https page. */
export function browserSaveEnv(): SaveEnv {
    return {
        support: saveSupport({ userAgent: navigator.userAgent, maxTouchPoints: navigator.maxTouchPoints ?? 0 }),
        hasPicker: typeof window.showSaveFilePicker === 'function',
        workerAllowed:
            window.isSecureContext && location.protocol === 'https:' && navigator.serviceWorker !== undefined,
    };
}

/**
 * Reports whether the plaintext size that the metadata envelope states
 * gives the ciphertext size that the server holds. The uploader chooses
 * the envelope, so a size that does not match marks the file as damaged
 * before the Blob limit or the size of a save relies on it.
 */
export function sizeMatches(s: Pick<E2ESave, 'plainSize' | 'cipherSize'>): boolean {
    return (
        Number.isSafeInteger(s.plainSize) &&
        s.plainSize >= 0 &&
        shc1StoredSize(s.plainSize, SHC1_CHUNK_SIZE) === s.cipherSize
    );
}

/** Throws the damaged-file error when the sizes of s do not match (sizeMatches). */
function checkSize(s: E2ESave): void {
    if (!sizeMatches(s)) {
        throw new Shc1Error('size_mismatch');
    }
}

/** A file to decrypt and save. */
export interface E2ESave {
    name: string;
    plainSize: number;
    cipherSize: number;
    header: Bytes;
    fileKey: FileKey;
    /** Returns the answer whose body is the end-to-end ciphertext. */
    fetchCiphertext(signal: AbortSignal): Promise<Response>;
    /** The largest file saved through a Blob. */
    blobMax: number;
    /** Called with the number of plaintext bytes saved so far. */
    onProgress?(saved: number): void;
}

/** The save does not fit the Blob of this browser. */
export class BlobTooLarge extends Error {
    constructor() {
        super('the file is larger than a Blob of this browser may hold');
        this.name = 'BlobTooLarge';
    }
}

/** Returns the answer of url, or throws its error answer as an ApiError. */
export async function fetchCiphertext(url: string, init: RequestInit): Promise<Response> {
    let res: Response;
    try {
        res = await fetch(url, { credentials: 'same-origin', cache: 'no-store', ...init });
    } catch (e) {
        if (e instanceof DOMException && e.name === 'AbortError') {
            throw e;
        }
        throw new ApiError(0, 'network');
    }
    if (!res.ok) {
        throw await readError(res);
    }
    return res;
}

/** Returns the plaintext stream of the ciphertext of s, counting the bytes for onProgress. */
async function plaintext(s: E2ESave, cipher: Shc1Cipher, signal: AbortSignal): Promise<ReadableStream<Bytes>> {
    const res = await s.fetchCiphertext(signal);
    if (res.body === null) {
        throw new ApiError(0, 'bad_response');
    }
    let saved = 0;
    const count = new TransformStream<Bytes, Bytes>({
        transform(chunk, controller) {
            saved += chunk.length;
            s.onProgress?.(saved);
            controller.enqueue(chunk);
        },
    });
    return res.body.pipeThrough(cipher.decryptStream(s.cipherSize)).pipeThrough(count);
}

/**
 * Asks where to save s with File System Access. Call it first in the click
 * handler: the browser shows the picker only right after a user action.
 */
export function pickSaveFile(name: string): Promise<FileSystemFileHandle> {
    const pick = window.showSaveFilePicker;
    if (pick === undefined) {
        return Promise.reject(new Error('File System Access is not available'));
    }
    return pick.call(window, { suggestedName: name });
}

/** Decrypts s into the file of handle; a failure aborts the file, which the browser then removes. */
export async function saveToFile(s: E2ESave, handle: FileSystemFileHandle, signal: AbortSignal): Promise<void> {
    checkSize(s);
    const cipher = await Shc1Cipher.create(s.header, s.fileKey);
    const writable = await handle.createWritable();
    let stream: ReadableStream<Bytes>;
    try {
        stream = await plaintext(s, cipher, signal);
    } catch (e) {
        await writable.abort().catch(() => {});
        throw e;
    }
    await stream.pipeTo(writable, { signal });
}

/** Returns the chunks of stream as transferable ArrayBuffers for the worker. */
function chunkSource(stream: ReadableStream<Bytes>, abort: () => void): ChunkSource {
    const reader = stream.getReader();
    return {
        async next() {
            const { value, done } = await reader.read();
            if (done) {
                return null;
            }
            return value.byteOffset === 0 && value.byteLength === value.buffer.byteLength
                ? value.buffer
                : value.slice().buffer;
        },
        cancel() {
            abort();
            void reader.cancel().catch(() => {});
        },
    };
}

/** Saves the plaintext of s as a Blob through a link with the download attribute. */
async function saveAsBlob(s: E2ESave, cipher: Shc1Cipher, signal: AbortSignal): Promise<void> {
    if (s.plainSize > s.blobMax) {
        throw new BlobTooLarge();
    }
    const parts: Bytes[] = [];
    const reader = (await plaintext(s, cipher, signal)).getReader();
    for (;;) {
        const { value, done } = await reader.read();
        if (done) {
            break;
        }
        parts.push(value);
    }
    const url = URL.createObjectURL(new Blob(parts, { type: 'application/octet-stream' }));
    const a = document.createElement('a');
    a.href = url;
    a.download = s.name;
    a.hidden = true;
    document.body.append(a);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(url), 60_000);
}

/**
 * Decrypts and saves s through the worker or a Blob. A worker that does not
 * activate within 5 seconds leaves the save to the Blob, within its limit.
 */
export async function saveDecrypted(s: E2ESave, method: 'serviceWorker' | 'blob', signal: AbortSignal): Promise<void> {
    checkSize(s);
    const cipher = await Shc1Cipher.create(s.header, s.fileKey);
    if (method === 'serviceWorker') {
        const reg = await registerDownloadWorker();
        if (reg !== null) {
            const controller = new AbortController();
            const stop = () => controller.abort();
            signal.addEventListener('abort', stop);
            try {
                const stream = await plaintext(s, cipher, controller.signal);
                await saveThroughWorker(reg, { filename: s.name, size: s.plainSize }, chunkSource(stream, stop));
            } finally {
                signal.removeEventListener('abort', stop);
            }
            return;
        }
    }
    await saveAsBlob(s, cipher, signal);
}
