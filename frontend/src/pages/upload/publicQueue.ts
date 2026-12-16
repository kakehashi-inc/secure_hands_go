// The upload queues of the upload pages of file request links: one per link
// for the life of the page. The upload tokens stay in memory, so unfinished
// uploads cannot go on after a reload; they are cancelled when the page
// goes away.
import { useSyncExternalStore } from 'react';
import { isApiError } from '../../api/client';
import { invalidate } from '../../api/query';
import type { MyFile } from '../../api/types';
import { browserUploaderKeys, keepUploaderKey } from '../../e2e/uploaderKeys';
import { pendingStore } from '../../uploads/pending';
import { publicTransport } from '../../uploads/publicTransport';
import { UploadQueue, type QueueView } from '../../uploads/queue';
import { DEFAULT_PARALLEL } from '../../uploads/uploadQueue';
import { linkAccess } from './linkAccess';

const queues = new Map<string, UploadQueue<MyFile>>();
let hooked = false;

/** Returns the query key of the public view of the link with token. */
export function publicRequestKey(token: string): string {
    return `public/requests/${token}`;
}

/** Cancels the unfinished uploads when the page goes away and asks before leaving while they run. */
function hookPage(): void {
    if (hooked) {
        return;
    }
    hooked = true;
    window.addEventListener('pagehide', () => queues.forEach(q => q.abandon()));
    window.addEventListener('beforeunload', e => {
        if ([...queues.values()].some(q => q.snapshot().active)) {
            e.preventDefault();
        }
    });
}

/** Returns the upload queue of the link with token, made on first use. */
export function publicQueue(token: string): UploadQueue<MyFile> {
    let queue = queues.get(token);
    if (queue === undefined) {
        hookPage();
        const transport = publicTransport(token, linkAccess(token));
        queue = new UploadQueue<MyFile>({
            transport: {
                ...transport,
                // A refusal may mean that the link stopped or asks for the password
                // again: the page reads the link again to show which.
                async create(body) {
                    try {
                        return await transport.create(body);
                    } catch (e) {
                        if (isApiError(e, 'not_found')) {
                            invalidate(publicRequestKey(token));
                        }
                        throw e;
                    }
                },
            },
            pending: pendingStore(null),
            parallel: () => DEFAULT_PARALLEL,
            now: () => Date.now(),
            random: Math.random,
            setTimeout: (fn, ms) => window.setTimeout(fn, ms),
            clearTimeout: id => window.clearTimeout(id),
            fileDone(file, e2e) {
                // The file key of an end-to-end file stays on this device so that its sender can open it later.
                const store = e2e === null ? null : browserUploaderKeys();
                if (e2e !== null && store !== null) {
                    void keepUploaderKey(store, token, file.id, e2e.fileKey)
                        .catch(() => undefined)
                        .then(() => invalidate(publicRequestKey(token)));
                    return;
                }
                invalidate(publicRequestKey(token));
            },
        });
        queues.set(token, queue);
    }
    return queue;
}

/** Returns the queue of the link with token as the page shows it and keeps it up to date. */
export function usePublicQueue(token: string): QueueView<MyFile> {
    const queue = publicQueue(token);
    return useSyncExternalStore(
        l => queue.subscribe(l),
        () => queue.snapshot()
    );
}
