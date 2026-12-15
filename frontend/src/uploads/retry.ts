// How the upload queue answers a failed request: whether it tries again and
// how long it waits first. The rules are the same for every chunk and for
// the completion.
import { ApiError } from '../api/client';

/** How many times one chunk (or the completion) is tried again. */
export const MAX_RETRIES = 5;
/** The waits before each retry in seconds, without the jitter. */
export const RETRY_DELAYS_S: readonly number[] = [1, 2, 4, 8, 16];
/** The longest Retry-After that is followed, in seconds. */
export const MAX_RETRY_AFTER_S = 60;

/**
 * Returns how long to wait before retry number attempt (1 to 5), in
 * milliseconds: Retry-After when the answer had one (at most 60 seconds),
 * otherwise 1, 2, 4, 8 or 16 seconds with up to 20% jitter either way.
 * random returns a number in [0, 1).
 */
export function retryDelayMs(attempt: number, retryAfter: number | null, random: () => number): number {
    if (retryAfter !== null && retryAfter >= 0) {
        return Math.min(retryAfter, MAX_RETRY_AFTER_S) * 1000;
    }
    const base = RETRY_DELAYS_S[Math.min(Math.max(attempt, 1), RETRY_DELAYS_S.length) - 1] * 1000;
    return Math.round(base * (0.8 + 0.4 * random()));
}

/**
 * What a failure means for the upload:
 * - retry: a passing problem (network, timeout, 408, 429, 5xx, a chunk sent twice at once)
 * - finalizing: the server is completing the upload; its state is polled
 * - incomplete: chunks are missing; they are sent again
 * - gone: the upload session no longer exists, expired or was revoked
 * - limited: the user has too many uploads open; the queue waits for one to end
 * - proxyTooLarge: a server in front of SecureHands refused the size of the request
 * - unreadable: the browser could not read the file
 * - fatal: anything else; the row fails with the error
 */
export type FailureKind =
    'retry' | 'finalizing' | 'incomplete' | 'gone' | 'limited' | 'proxyTooLarge' | 'unreadable' | 'fatal';

const RETRY_STATUSES = new Set([408, 429, 500, 502, 503, 504]);

/** Sorts a failure of an upload request into what the queue does next. */
export function classifyFailure(err: unknown): FailureKind {
    if (err instanceof DOMException) {
        if (err.name === 'TimeoutError') {
            return 'retry';
        }
        return err.name === 'NotReadableError' || err.name === 'NotFoundError' ? 'unreadable' : 'fatal';
    }
    if (!(err instanceof ApiError)) {
        return 'fatal';
    }
    if (err.status === 0) {
        return 'retry';
    }
    switch (err.code) {
        case 'upload_not_found':
        case 'upload_expired':
        case 'upload_revoked':
            return 'gone';
        case 'upload_incomplete':
            return 'incomplete';
        case 'concurrency_limited':
            return 'limited';
        case 'state_conflict':
            if (err.params.reason === 'chunk_in_progress') {
                return 'retry';
            }
            return err.params.reason === 'upload_finalizing' ? 'finalizing' : 'fatal';
    }
    if (err.status === 413) {
        return err.code === 'bad_response' ? 'proxyTooLarge' : 'fatal';
    }
    return RETRY_STATUSES.has(err.status) ? 'retry' : 'fatal';
}
