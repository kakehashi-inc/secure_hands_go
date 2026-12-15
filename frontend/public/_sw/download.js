// The download Service Worker, in its verification form: it serves the data
// that a page hands over a MessageChannel as an attachment, under its scope.
//
// 1. A page posts {type: 'register', id, filename, size} with a port; the
//    worker answers {type: 'registered'} on the port.
// 2. The page opens <scope><id> in a hidden frame within 30 seconds.
// 3. The worker answers that request with a stream that asks the page for
//    each chunk ({type: 'pull'}); the page answers {type: 'chunk', data} with
//    an ArrayBuffer, {type: 'end'} after the last chunk or {type: 'error'}.
'use strict';

/** How long a registered download waits for its request. */
const OPEN_TIMEOUT_MS = 30000;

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
    const port = event.ports[0];
    if (!msg || msg.type !== 'register' || !port) {
        return;
    }
    if (typeof msg.id !== 'string' || !ID_PATTERN.test(msg.id) || typeof msg.filename !== 'string') {
        port.close();
        return;
    }
    if (!Number.isSafeInteger(msg.size) || msg.size < 0) {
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
        new Response(streamFrom(entry.port), {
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

/** Returns a stream that pulls each chunk from the page over port. */
function streamFrom(port) {
    let answer = null;
    port.onmessage = event => {
        const deliver = answer;
        answer = null;
        if (deliver) {
            deliver(event.data);
        }
    };
    return new ReadableStream({
        pull(controller) {
            return new Promise(resolve => {
                answer = msg => {
                    if (msg && msg.type === 'chunk' && msg.data instanceof ArrayBuffer) {
                        controller.enqueue(new Uint8Array(msg.data));
                    } else if (msg && msg.type === 'end') {
                        controller.close();
                        port.close();
                    } else {
                        controller.error(new Error('the page stopped the download'));
                        port.close();
                    }
                    resolve();
                };
                port.postMessage({ type: 'pull' });
            });
        },
        cancel() {
            port.postMessage({ type: 'cancel' });
            port.close();
        },
    });
}

/**
 * Returns the Content-Disposition of an attachment named filename: an ASCII
 * substitute in filename and the exact name in filename* (RFC 6266).
 */
function contentDisposition(filename) {
    const ascii = filename.replace(/[^\x20-\x7e]|["\\%]/g, '_') || 'download';
    const encoded = encodeURIComponent(filename).replace(
        /['()*]/g,
        c => '%' + c.charCodeAt(0).toString(16).toUpperCase()
    );
    return 'attachment; filename="' + ascii + "\"; filename*=UTF-8''" + encoded;
}
