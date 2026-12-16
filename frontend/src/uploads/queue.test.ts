import { describe, expect, it } from 'vitest';
import { ApiError } from '../api/client';
import type { FileItem, UploadCreate, UploadSession } from '../api/types';
import { pendingStore } from './pending';
import { FINALIZING_POLL_MS, LIMITED_WAIT_MS, RATE_LIMITED_WAIT_MS, UploadQueue, type UploadTransport } from './queue';

/** Lets every settled promise run its handlers. */
async function settle(): Promise<void> {
    for (let i = 0; i < 20; i++) {
        await new Promise(r => setTimeout(r, 0));
    }
}

interface Call {
    op: string;
    id?: string;
    index?: number;
    keepalive?: boolean;
    resolve: (v?: unknown) => void;
    reject: (e: unknown) => void;
}

/** A queue with a transport whose answers the test gives, and timers the test moves. */
function setup(opts: { parallel?: number; chunk?: number } = {}) {
    const chunk = opts.chunk ?? 4;
    const calls: Call[] = [];
    let sessions = 0;
    let now = 1_000_000;
    let timerId = 0;
    const timers = new Map<number, { at: number; fn: () => void }>();
    const storage = new Map<string, string>();
    const pending = pendingStore({
        getItem: k => storage.get(k) ?? null,
        setItem: (k, v) => void storage.set(k, v),
        removeItem: k => void storage.delete(k),
        clear: () => storage.clear(),
        key: () => null,
        length: 0,
    });
    const done: FileItem[] = [];
    const call = (op: string, extra: Partial<Call> = {}) =>
        new Promise<unknown>((resolve, reject) => calls.push({ op, resolve, reject, ...extra }));
    const transport: UploadTransport = {
        create: (body: UploadCreate) => {
            const id = `s${++sessions}`;
            return call('create', { id }).then(() => ({
                id,
                chunk_size: chunk,
                chunk_body_size: chunk,
                chunk_count: Math.max(1, Math.ceil(body.size / chunk)),
                upload_expires_at: '2026-12-16T00:00:00Z',
            }));
        },
        putChunk: (id, index, _body, signal) =>
            new Promise((resolve, reject) => {
                calls.push({ op: 'put', id, index, resolve: () => resolve(), reject });
                signal.addEventListener('abort', () => reject(new DOMException('aborted', 'AbortError')));
            }),
        complete: id => call('complete', { id }).then(() => ({ id: 1, name: id }) as unknown as FileItem),
        get: id => call('get', { id }) as Promise<UploadSession>,
        abort: (id, keepalive) => call('abort', { id, keepalive }).then(() => undefined),
    };
    const queue = new UploadQueue({
        transport,
        pending,
        parallel: () => opts.parallel ?? 2,
        now: () => now,
        random: () => 0.5,
        setTimeout(fn, ms) {
            timers.set(++timerId, { at: now + ms, fn });
            return timerId;
        },
        clearTimeout: id => void timers.delete(id),
        fileDone: f => done.push(f),
    });
    return {
        queue,
        calls,
        done,
        pending,
        open: (op: string) => calls.filter(c => c.op === op && !(c as { settled?: boolean }).settled),
        /** Answers the first unanswered call of op. */
        answer(op: string, value?: unknown, match?: (c: Call) => boolean) {
            const c = calls.find(x => x.op === op && !(x as { settled?: boolean }).settled && (match?.(x) ?? true));
            if (c === undefined) {
                throw new Error(`no open ${op}`);
            }
            (c as { settled?: boolean }).settled = true;
            if (value instanceof Error || value instanceof DOMException) {
                c.reject(value);
            } else {
                c.resolve(value);
            }
        },
        async advance(ms: number) {
            now += ms;
            for (const [id, t] of [...timers].sort((a, b) => a[1].at - b[1].at)) {
                if (t.at <= now) {
                    timers.delete(id);
                    t.fn();
                }
            }
            await settle();
        },
    };
}

const file = (name: string, size: number) => new File([new Uint8Array(size)], name, { type: 'text/plain' });
const LIMITS = { expires_in: 86400, unlimited_downloads: true as const };

describe('UploadQueue', () => {
    it('sends chunks in order with the parallel limit and completes each file', async () => {
        const t = setup({ parallel: 2 });
        t.queue.add([file('a.txt', 10), file('b.txt', 3)], LIMITS);
        await settle();
        expect(t.open('create')).toHaveLength(1);
        t.answer('create');
        await settle();
        expect(t.pending.list()).toEqual(['s1']);
        expect(t.open('put').map(c => c.index)).toEqual([0, 1]);
        t.answer('put');
        await settle();
        expect(t.open('put').map(c => c.index)).toEqual([1, 2]);
        t.answer('put');
        await settle();
        // Every chunk of a.txt is under way, so b.txt gets its session.
        expect(t.open('create')).toHaveLength(1);
        t.answer('put');
        await settle();
        expect(t.open('complete')).toHaveLength(1);
        t.answer('complete');
        t.answer('create');
        await settle();
        expect(t.queue.snapshot().rows[0].state).toBe('done');
        t.answer('put');
        await settle();
        t.answer('complete');
        await settle();
        const view = t.queue.snapshot();
        expect(view.rows.map(r => r.state)).toEqual(['done', 'done']);
        expect(view.done).toBe(2);
        expect(view.active).toBe(false);
        expect(t.done).toHaveLength(2);
        expect(t.pending.list()).toEqual([]);
    });

    it('retries a chunk five times, fails, and goes on from the missing chunks', async () => {
        const t = setup({ parallel: 1 });
        t.queue.add([file('a.txt', 8)], LIMITS);
        await settle();
        t.answer('create');
        await settle();
        t.answer('put');
        await settle();
        for (let i = 0; i < 5; i++) {
            t.answer('put', new ApiError(503, 'server_busy'));
            await settle();
            expect(t.queue.snapshot().rows[0].state).toBe('uploading');
            await t.advance(20_000);
        }
        t.answer('put', new ApiError(0, 'network'));
        await settle();
        const row = t.queue.snapshot().rows[0];
        expect(row.state).toBe('failed');
        expect(row.error).toEqual({ kind: 'network' });
        expect(t.pending.list()).toEqual(['s1']);

        t.queue.retry(row.id);
        await settle();
        t.answer('get', { status: 'open', received_chunks: [0] });
        await settle();
        expect(t.open('put').map(c => c.index)).toEqual([1]);
        t.answer('put');
        await settle();
        t.answer('complete');
        await settle();
        expect(t.queue.snapshot().rows[0].state).toBe('done');
    });

    it('waits for a completing upload and fetches the file when it is done', async () => {
        const t = setup();
        t.queue.add([file('a.txt', 2)], LIMITS);
        await settle();
        t.answer('create');
        await settle();
        t.answer('put');
        await settle();
        t.answer('complete', new ApiError(409, 'state_conflict', { reason: 'upload_finalizing' }));
        await settle();
        expect(t.queue.snapshot().rows[0].state).toBe('completing');
        await t.advance(FINALIZING_POLL_MS);
        t.answer('get', { status: 'completing', received_chunks: [0] });
        await settle();
        await t.advance(FINALIZING_POLL_MS);
        t.answer('get', { status: 'completed', received_chunks: [0] });
        await settle();
        t.answer('complete');
        await settle();
        expect(t.queue.snapshot().rows[0].state).toBe('done');
    });

    it('sends the chunks that the server lacks when the completion says so', async () => {
        const t = setup();
        t.queue.add([file('a.txt', 8)], LIMITS);
        await settle();
        t.answer('create');
        await settle();
        t.answer('put');
        t.answer('put');
        await settle();
        t.answer('complete', new ApiError(409, 'upload_incomplete', { missing_chunks: 1 }));
        await settle();
        t.answer('get', { status: 'open', received_chunks: [1] });
        await settle();
        expect(t.open('put').map(c => c.index)).toEqual([0]);
        t.answer('put');
        await settle();
        t.answer('complete');
        await settle();
        expect(t.queue.snapshot().rows[0].state).toBe('done');
    });

    it('cancels a row: aborts its chunks and its session', async () => {
        const t = setup();
        t.queue.add([file('a.txt', 8)], LIMITS);
        await settle();
        t.answer('create');
        await settle();
        const id = t.queue.snapshot().rows[0].id;
        t.queue.cancel(id);
        await settle();
        expect(t.queue.snapshot().rows[0].state).toBe('cancelled');
        expect(t.open('abort')).toMatchObject([{ id: 's1', keepalive: false }]);
        t.answer('abort');
        await settle();
        expect(t.pending.list()).toEqual([]);
    });

    it('pauses and resumes a row', async () => {
        const t = setup({ parallel: 1 });
        t.queue.add([file('a.txt', 8)], LIMITS);
        await settle();
        t.answer('create');
        await settle();
        const id = t.queue.snapshot().rows[0].id;
        t.queue.pause(id);
        t.answer('put');
        await settle();
        expect(t.open('put')).toHaveLength(0);
        expect(t.queue.snapshot().rows[0]).toMatchObject({ state: 'paused', sent: 4 });
        t.queue.resume(id);
        await settle();
        expect(t.open('put').map(c => c.index)).toEqual([1]);
    });

    it('waits when too many uploads are open and asks again', async () => {
        const t = setup();
        t.queue.add([file('a.txt', 2)], LIMITS);
        await settle();
        t.answer('create', new ApiError(429, 'concurrency_limited', { limit: 10, kind: 'uploads' }));
        await settle();
        expect(t.queue.snapshot().rows[0]).toMatchObject({ state: 'waiting', limited: true });
        expect(t.open('create')).toHaveLength(0);
        await t.advance(LIMITED_WAIT_MS);
        expect(t.open('create')).toHaveLength(1);
        expect(t.queue.snapshot().rows[0].limited).toBe(false);
    });

    it('holds every waiting row for Retry-After when the rate of new sessions is refused', async () => {
        const t = setup();
        t.queue.add([file('a.txt', 2), file('b.txt', 2)], { comment: 'hi' });
        await settle();
        t.answer('create', new ApiError(429, 'rate_limited', {}, 120));
        await settle();
        const view = t.queue.snapshot();
        expect(view.rateLimitedUntil).toBe(1_000_000 + 120_000);
        expect(view.rows.map(r => [r.state, r.limited])).toEqual([
            ['waiting', true],
            ['waiting', true],
        ]);
        await t.advance(119_000);
        expect(t.open('create')).toHaveLength(0);
        await t.advance(1_000);
        expect(t.open('create')).toHaveLength(1);
        expect(t.queue.snapshot().rateLimitedUntil).toBeNull();
    });

    it('waits a minute when the refused rate comes without Retry-After', async () => {
        const t = setup();
        t.queue.add([file('a.txt', 2)], LIMITS);
        await settle();
        t.answer('create', new ApiError(429, 'rate_limited', {}));
        await settle();
        await t.advance(RATE_LIMITED_WAIT_MS - 1);
        expect(t.open('create')).toHaveLength(0);
        await t.advance(1);
        expect(t.open('create')).toHaveLength(1);
    });

    it('fails a row with the error of the server', async () => {
        const t = setup();
        t.queue.add([file('a.txt', 2)], LIMITS);
        await settle();
        t.answer('create', new ApiError(413, 'quota_exceeded', { limit: 10 }));
        await settle();
        const row = t.queue.snapshot().rows[0];
        expect(row.state).toBe('failed');
        expect(row.error).toMatchObject({ kind: 'api', error: { code: 'quota_exceeded' } });
    });

    it('fails a file that cannot be read', async () => {
        const t = setup();
        const broken = file('a.txt', 2);
        Object.defineProperty(broken, 'slice', {
            value: () => ({ arrayBuffer: () => Promise.reject(new DOMException('gone', 'NotReadableError')) }),
        });
        t.queue.add([broken], LIMITS);
        await settle();
        expect(t.queue.snapshot().rows[0]).toMatchObject({ state: 'failed', error: { kind: 'unreadable' } });
        expect(t.open('create')).toHaveLength(0);
    });

    it('cancels the open sessions with keepalive when the page goes away', async () => {
        const t = setup();
        t.queue.add([file('a.txt', 8)], LIMITS);
        await settle();
        t.answer('create');
        await settle();
        t.queue.abandon();
        await settle();
        expect(t.open('abort')).toMatchObject([{ id: 's1', keepalive: true }]);
        expect(t.queue.snapshot().active).toBe(false);
    });

    it('creates a new session when the old one expired', async () => {
        const t = setup();
        t.queue.add([file('a.txt', 2)], LIMITS);
        await settle();
        t.answer('create');
        await settle();
        t.answer('put', new ApiError(410, 'upload_expired'));
        await settle();
        const row = t.queue.snapshot().rows[0];
        expect(row.state).toBe('failed');
        expect(t.pending.list()).toEqual([]);
        t.queue.retry(row.id);
        await settle();
        t.answer('get', new ApiError(410, 'upload_expired'));
        await settle();
        expect(t.open('create')).toHaveLength(1);
    });
});
