// Saving downloads through the Service Worker <base path>/_sw/download.js: the
// page hands the worker the file in chunks over a MessageChannel, and the
// worker answers a hidden frame's request under its scope with them as an
// attachment.
import { sitePath } from '../basePath';
import { createWorkerRegistrar, type RegisterWorker } from './registrar';

/** How long the worker may take to request the first chunk. */
const START_TIMEOUT_MS = 30_000;

/** How often the page tells the worker that a transfer is still running. */
const PING_INTERVAL_MS = 10_000;

/** How long the hidden frame stays after the last chunk. */
const FRAME_REMOVAL_DELAY_MS = 10_000;

/** The URL of the worker script under the base path. */
export const WORKER_SCRIPT_URL = sitePath('/_sw/download.js');

/** The scope of the worker under the base path. */
export const WORKER_SCOPE = sitePath('/_sw/dl/');

/** Registers the worker of this site (see createWorkerRegistrar). */
export const registerDownloadWorker: RegisterWorker = createWorkerRegistrar({
    trustedTypes: window.trustedTypes,
    serviceWorker: navigator.serviceWorker,
    scriptURL: WORKER_SCRIPT_URL,
    scope: WORKER_SCOPE,
});

/** The data of a file to save, read chunk by chunk. */
export interface ChunkSource {
    /** Returns the next chunk, or null after the last one. */
    next(): Promise<ArrayBuffer | null>;
    /** Stops reading; called when the download fails or is canceled. */
    cancel(): void;
}

const ID_ALPHABET = 'abcdefghijklmnopqrstuvwxyz234567';

/** Returns a random ID of 26 characters for the address of one download. */
export function randomDownloadId(): string {
    const bytes = crypto.getRandomValues(new Uint8Array(26));
    return Array.from(bytes, b => ID_ALPHABET[b & 31]).join('');
}

/**
 * Saves the data of source as filename through the active worker of reg. It
 * resolves after the last chunk is handed over, and rejects when the worker
 * does not start within 30 seconds, the source fails, or the browser cancels
 * the download.
 */
export function saveThroughWorker(
    reg: ServiceWorkerRegistration,
    file: { filename: string; size: number },
    source: ChunkSource
): Promise<void> {
    const worker = reg.active;
    if (worker === null) {
        return Promise.reject(new Error('the worker is not active'));
    }
    const id = randomDownloadId();
    const channel = new MessageChannel();
    const port = channel.port1;
    return new Promise<void>((resolve, reject) => {
        let frame: HTMLIFrameElement | null = null;
        let started = false;
        let finished = false;
        const ping = setInterval(() => worker.postMessage({ type: 'ping' }), PING_INTERVAL_MS);
        const startTimer = setTimeout(() => {
            if (!started) {
                fail(new Error('the worker did not start the download'));
            }
        }, START_TIMEOUT_MS);
        const finish = (): void => {
            finished = true;
            clearInterval(ping);
            clearTimeout(startTimer);
            port.close();
            if (frame !== null) {
                const f = frame;
                setTimeout(() => f.remove(), FRAME_REMOVAL_DELAY_MS);
            }
        };
        const fail = (err: unknown): void => {
            if (finished) {
                return;
            }
            port.postMessage({ type: 'error' });
            source.cancel();
            finish();
            reject(err);
        };
        port.onmessage = async (event: MessageEvent) => {
            const type: unknown = event.data?.type;
            if (finished) {
                return;
            }
            if (type === 'registered') {
                frame = document.createElement('iframe');
                frame.hidden = true;
                frame.src = WORKER_SCOPE + id;
                document.body.append(frame);
            } else if (type === 'pull') {
                started = true;
                try {
                    const chunk = await source.next();
                    if (chunk === null) {
                        port.postMessage({ type: 'end' });
                        finish();
                        resolve();
                    } else {
                        port.postMessage({ type: 'chunk', data: chunk }, [chunk]);
                    }
                } catch (e) {
                    fail(e);
                }
            } else if (type === 'cancel') {
                fail(new Error('the download was canceled'));
            }
        };
        worker.postMessage({ type: 'register', id, filename: file.filename, size: file.size }, [channel.port2]);
    });
}
