// The download Service Worker: it serves the data that a page hands over a
// MessageChannel as an attachment, under its scope. The data is the
// plaintext that the page decrypted; the worker keeps none of it.
//
// 1. A page posts {type: 'register', id, filename, size} with a port; the
//    worker answers {type: 'registered'} on the port.
// 2. The page opens <scope><id> in a hidden frame within 30 seconds.
// 3. The worker answers that request with a stream that asks the page for
//    each chunk ({type: 'pull'}); the page answers {type: 'chunk', data} with
//    an ArrayBuffer, {type: 'end'} after the last chunk or {type: 'error'}
//    at any time. The stream fails when the chunks do not add up to size.
// 4. While a transfer runs the page posts {type: 'ping'} to the worker, which
//    keeps the worker alive and needs no answer.
'use strict';

/** How long a registered download waits for its request. */
const OPEN_TIMEOUT_MS = 30000;

/** The most downloads that may wait for their request at once. */
const MAX_PENDING = 16;

/** The longest file name, in UTF-16 code units. */
const MAX_FILENAME_LENGTH = 1024;

const ID_PATTERN = /^[a-z2-7]{26}$/;

/** Downloads that are registered and not yet requested, by ID. */
const pending = new Map();

self.addEventListener('install', () => {
    self.skipWaiting();
});

self.addEventListener('activate', event => {
    event.waitUntil(self.clients.claim());
});

self.addEventListener('message', event => {
    if (event.origin !== self.location.origin) {
        return;
    }
    const msg = event.data;
    if (!msg || msg.type === 'ping') {
        return;
    }
    const port = event.ports[0];
    if (msg.type !== 'register' || !port) {
        return;
    }
    if (!validRegistration(msg) || pending.has(msg.id) || pending.size >= MAX_PENDING) {
        port.close();
        return;
    }
    const timer = setTimeout(() => {
        pending.delete(msg.id);
        port.close();
    }, OPEN_TIMEOUT_MS);
    pending.set(msg.id, { port, filename: msg.filename, size: msg.size, timer });
    port.postMessage({ type: 'registered' });
});

/** Reports whether msg is a registration with a valid ID, file name and size. */
function validRegistration(msg) {
    return (
        typeof msg.id === 'string' &&
        ID_PATTERN.test(msg.id) &&
        typeof msg.filename === 'string' &&
        msg.filename.length > 0 &&
        msg.filename.length <= MAX_FILENAME_LENGTH &&
        Number.isSafeInteger(msg.size) &&
        msg.size >= 0
    );
}

self.addEventListener('fetch', event => {
    const request = event.request;
    const scope = self.registration.scope;
    if (request.method !== 'GET' || !request.url.startsWith(scope)) {
        return;
    }
    const id = request.url.slice(scope.length);
    const entry = pending.get(id);
    if (!entry) {
        return;
    }
    pending.delete(id);
    clearTimeout(entry.timer);
    event.respondWith(
        new Response(streamFrom(entry.port, entry.size), {
            headers: {
                'Content-Type': 'application/octet-stream',
                'Content-Disposition': contentDisposition(entry.filename),
                'Content-Length': String(entry.size),
                'X-Content-Type-Options': 'nosniff',
                'Cache-Control': 'no-store',
            },
        })
    );
});

/**
 * Returns a stream of exactly size bytes that pulls each chunk from the page
 * over port. An error from the page at any time, a chunk that is not an
 * ArrayBuffer, more bytes than size, or an end before size bytes fail it.
 */
function streamFrom(port, size) {
    let received = 0;
    let answer = null;
    let failed = false;
    let stream = null;
    const stop = reason => {
        if (failed) {
            return;
        }
        failed = true;
        port.close();
        if (stream) {
            stream.error(new Error(reason));
        }
    };
    port.onmessage = event => {
        const msg = event.data;
        if (msg && msg.type === 'error') {
            const deliver = answer;
            answer = null;
            stop('the page stopped the download');
            if (deliver) {
                deliver(null);
            }
            return;
        }
        const deliver = answer;
        answer = null;
        if (deliver) {
            deliver(msg);
        } else {
            stop('the page sent data that was not asked for');
        }
    };
    return new ReadableStream({
        start(controller) {
            stream = controller;
        },
        pull(controller) {
            if (failed) {
                return undefined;
            }
            return new Promise(resolve => {
                answer = msg => {
                    if (failed) {
                        resolve();
                        return;
                    }
                    if (msg && msg.type === 'chunk' && msg.data instanceof ArrayBuffer) {
                        received += msg.data.byteLength;
                        if (received > size) {
                            stop('the page sent more data than the size');
                        } else {
                            controller.enqueue(new Uint8Array(msg.data));
                        }
                    } else if (msg && msg.type === 'end') {
                        if (received === size) {
                            controller.close();
                            port.close();
                        } else {
                            stop('the download ended before its size');
                        }
                    } else {
                        stop('the page sent an unknown message');
                    }
                    resolve();
                };
                port.postMessage({ type: 'pull' });
            });
        },
        cancel() {
            if (!failed) {
                failed = true;
                port.postMessage({ type: 'cancel' });
                port.close();
            }
        },
    });
}

/**
 * Returns the Content-Disposition of an attachment named filename: an ASCII
 * substitute in filename and the exact name in filename* (RFC 6266).
 */
function contentDisposition(filename) {
    const ascii = filename.replace(/[^\x20-\x7e]|["\\%]/g, '_') || 'download';
    const encoded = encodeURIComponent(filename.toWellFormed ? filename.toWellFormed() : filename).replace(
        /['()*]/g,
        c => '%' + c.charCodeAt(0).toString(16).toUpperCase()
    );
    return 'attachment; filename="' + ascii + "\"; filename*=UTF-8''" + encoded;
}
