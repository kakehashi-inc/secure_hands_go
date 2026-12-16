// The upload queue of the tab: it sends files in the order they were added,
// in chunks with up to a fixed number of requests at once across the whole
// queue, retries passing failures, and cancels the sessions it leaves
// behind. It does not touch the DOM; the transport and the timers are given,
// so that tests can drive it.
import type { FileItem, PublicUploadCreate, UploadCreate, UploadCreated, UploadSession } from '../api/types';
import { isApiError, type ApiError } from '../api/client';
import type { PreparedE2E } from '../e2e/upload';
import type { PendingStore } from './pending';
import { MAX_RETRIES, classifyFailure, retryDelayMs, type FailureKind } from './retry';

/** How often a completing upload is checked, in milliseconds. */
export const FINALIZING_POLL_MS = 2_000;
/** How long a completing upload is waited for, in milliseconds. */
export const FINALIZING_LIMIT_MS = 130_000;
/** How long the queue waits before it asks again for an upload session that the limit refused. */
export const LIMITED_WAIT_MS = 15_000;
/** How long the queue waits after a refused rate of new sessions without Retry-After, in milliseconds. */
export const RATE_LIMITED_WAIT_MS = 60_000;
/** How long speeds are averaged over, in milliseconds. */
const SPEED_WINDOW_MS = 10_000;

/** The body that creates an upload session; comment is for the uploads through a file request link. */
export type CreateBody = UploadCreate & Pick<PublicUploadCreate, 'comment'>;

/** The requests of the upload API; F is what the completion returns. */
export interface UploadTransport<F = FileItem> {
    create(body: CreateBody): Promise<UploadCreated>;
    putChunk(id: string, index: number, body: ArrayBuffer, signal: AbortSignal): Promise<void>;
    complete(id: string): Promise<F>;
    get(id: string): Promise<UploadSession>;
    /** Cancels the session; keepalive lets the request outlive the page. */
    abort(id: string, keepalive: boolean): Promise<void>;
}

/** What the queue needs from its surroundings. */
export interface QueueEnv<F = FileItem> {
    transport: UploadTransport<F>;
    pending: PendingStore;
    /** The number of chunks sent at once across the queue. */
    parallel(): number;
    now(): number;
    random(): number;
    setTimeout(fn: () => void, ms: number): number;
    clearTimeout(id: number): void;
    /** Called when a file was uploaded; e2e is its end-to-end form for an end-to-end upload. */
    fileDone?(file: F, e2e: PreparedE2E | null): void;
}

/**
 * Prepares a file of a batch for an end-to-end upload, with the comment of
 * the batch for an upload through a link.
 */
export type E2EPrepare = (file: File, comment: string | undefined) => Promise<PreparedE2E>;

export type RowState = 'waiting' | 'uploading' | 'paused' | 'completing' | 'done' | 'failed' | 'cancelled';

/** Why a row failed. */
export type RowError =
    | { kind: 'api'; error: ApiError }
    | { kind: 'network' }
    | { kind: 'unreadable' }
    | { kind: 'proxyTooLarge' }
    | { kind: 'gone'; error: ApiError }
    | { kind: 'e2e'; error: unknown };

/** The fields of the create body that one drop or selection fixes for its files. */
export type BatchFields = Omit<CreateBody, 'name' | 'size' | 'content_type'>;

/** A row of the queue as the screens show it. */
export interface RowView<F = FileItem> {
    id: number;
    name: string;
    size: number;
    type: string;
    state: RowState;
    /** Bytes the server has received. */
    sent: number;
    /** Bytes per second over the last seconds, or null before the first chunk. */
    speed: number | null;
    /** Seconds left at the current speed, or null when unknown. */
    remaining: number | null;
    /** The row waits because too many uploads are open or too many were started. */
    limited: boolean;
    error: RowError | null;
    file: F | null;
    /** The file that the upload replaces. */
    replaceFileId: number | null;
    /** The end-to-end form of an end-to-end upload once it is prepared, or null. */
    e2e: PreparedE2E | null;
    /** The row is an end-to-end upload. */
    encrypted: boolean;
}

/** The whole queue as the screens show it. */
export interface QueueView<F = FileItem> {
    rows: readonly RowView<F>[];
    done: number;
    total: number;
    /** Seconds left for every unfinished row at the current speed, or null. */
    remaining: number | null;
    /** Some row is not finished, so leaving the page cancels uploads. */
    active: boolean;
    /**
     * The time (milliseconds since the epoch) until which no new upload
     * starts because the server refused the rate of new sessions, or null.
     */
    rateLimitedUntil: number | null;
}

const PENDING = 0;
const IN_FLIGHT = 1;
const DONE = 2;
const WAITING = 3;

interface Session {
    id: string;
    chunkSize: number;
    count: number;
}

interface Row<F> {
    id: number;
    blob: File;
    name: string;
    size: number;
    type: string;
    fields: BatchFields;
    state: RowState;
    /** The row was paused; it keeps its session. */
    paused: boolean;
    session: Session | null;
    chunks: Uint8Array;
    attempts: number[];
    createAttempts: number;
    completeAttempts: number;
    finalizingSince: number | null;
    controllers: Set<AbortController>;
    timers: Set<number>;
    sent: number;
    samples: { at: number; sent: number }[];
    /** A waiting row is not started before this time. */
    heldUntil: number | null;
    /** The hold is the limit of open uploads. */
    limited: boolean;
    error: RowError | null;
    file: F | null;
    /** Changes on every reset; answers of an older attempt are ignored. */
    epoch: number;
    /** Prepares the end-to-end form of an end-to-end upload, or null. */
    prepare: E2EPrepare | null;
    /** The end-to-end form, kept for a new session of the same row. */
    prepared: PreparedE2E | null;
}

/** A failure to prepare the end-to-end form of a file. */
class E2EPrepareError extends Error {
    constructor(readonly cause: unknown) {
        super('the file could not be prepared for end-to-end encryption');
        this.name = 'E2EPrepareError';
    }
}

function isFinal(state: RowState): boolean {
    return state === 'done' || state === 'failed' || state === 'cancelled';
}

/** An upload queue; F is what the completion of an upload returns. */
export class UploadQueue<F = FileItem> {
    private rows: Row<F>[] = [];
    private nextId = 1;
    private creating = false;
    /** No session is created before this time; the server refused the rate of new sessions. */
    private rateHeldUntil: number | null = null;
    private rateTimer: number | null = null;
    private listeners = new Set<() => void>();
    private view: QueueView<F> | null = null;

    constructor(private env: QueueEnv<F>) {}

    /**
     * Adds files with the fields of their drop or selection; they start in
     * turn. With prepare, they are sent with end-to-end encryption.
     */
    add(files: readonly File[], fields: BatchFields, prepare: E2EPrepare | null = null): void {
        for (const file of files) {
            this.rows.push({
                id: this.nextId++,
                blob: file,
                name: file.name,
                size: file.size,
                type: file.type,
                fields,
                state: 'waiting',
                paused: false,
                session: null,
                chunks: new Uint8Array(0),
                attempts: [],
                createAttempts: 0,
                completeAttempts: 0,
                finalizingSince: null,
                controllers: new Set(),
                timers: new Set(),
                sent: 0,
                samples: [],
                heldUntil: null,
                limited: false,
                error: null,
                file: null,
                epoch: 0,
                prepare,
                prepared: null,
            });
        }
        this.changed();
        this.pump();
    }

    /** Calls listener on every change; returns the function that stops it. */
    subscribe(listener: () => void): () => void {
        this.listeners.add(listener);
        return () => this.listeners.delete(listener);
    }

    /** Returns the queue as the screens show it; the same object until it changes. */
    snapshot(): QueueView<F> {
        if (this.view === null) {
            this.view = this.buildView();
        }
        return this.view;
    }

    /** Stops sending new chunks of the row; the chunks under way finish. */
    pause(id: number): void {
        const row = this.find(id);
        if (row === undefined || isFinal(row.state) || row.state === 'completing') {
            return;
        }
        row.paused = true;
        row.state = 'paused';
        this.changed();
    }

    /** Continues a paused row. */
    resume(id: number): void {
        const row = this.find(id);
        if (row === undefined || row.state !== 'paused') {
            return;
        }
        row.paused = false;
        row.state = row.session === null ? 'waiting' : 'uploading';
        this.changed();
        this.pump();
    }

    /** Pauses every row that is waiting or sending. */
    pauseAll(): void {
        for (const row of this.rows) {
            if (row.state === 'waiting' || row.state === 'uploading') {
                row.paused = true;
                row.state = 'paused';
            }
        }
        this.changed();
    }

    /** Continues every paused row. */
    resumeAll(): void {
        for (const row of this.rows) {
            if (row.state === 'paused') {
                row.paused = false;
                row.state = row.session === null ? 'waiting' : 'uploading';
            }
        }
        this.changed();
        this.pump();
    }

    /** Cancels the row and its upload session. */
    cancel(id: number): void {
        const row = this.find(id);
        if (row === undefined || row.state === 'done' || row.state === 'cancelled') {
            return;
        }
        this.stop(row);
        row.state = 'cancelled';
        const session = row.session;
        if (session !== null) {
            this.env.transport.abort(session.id, false).then(
                () => this.env.pending.remove(session.id),
                () => this.env.pending.remove(session.id)
            );
        }
        this.changed();
        this.pump();
    }

    /**
     * Sends a failed row again: from the chunks that the server lacks when
     * its session is still open, otherwise with a new session.
     */
    retry(id: number): void {
        const row = this.find(id);
        if (row === undefined || row.state !== 'failed') {
            return;
        }
        row.error = null;
        row.epoch++;
        row.createAttempts = 0;
        row.completeAttempts = 0;
        row.finalizingSince = null;
        const session = row.session;
        if (session === null) {
            row.state = 'waiting';
            this.changed();
            this.pump();
            return;
        }
        row.state = 'uploading';
        row.paused = false;
        row.chunks.fill(WAITING);
        row.attempts = row.attempts.map(() => 0);
        this.changed();
        const epoch = row.epoch;
        this.env.transport.get(session.id).then(
            s => {
                if (row.epoch !== epoch || row.state !== 'uploading') {
                    return;
                }
                if (s.status === 'completed') {
                    this.startComplete(row);
                    return;
                }
                if (s.status === 'completing') {
                    row.state = 'completing';
                    row.finalizingSince = this.env.now();
                    this.changed();
                    this.pollFinalizing(row);
                    return;
                }
                if (s.status !== 'open') {
                    this.restartSession(row);
                    return;
                }
                this.markReceived(row, s.received_chunks);
                this.changed();
                this.pump();
            },
            err => {
                if (row.epoch !== epoch) {
                    return;
                }
                if (classifyFailure(err) === 'gone') {
                    this.restartSession(row);
                } else {
                    this.fail(row, this.errorOf(err, classifyFailure(err)));
                }
            }
        );
    }

    /** Removes the uploaded rows. */
    clearDone(): void {
        this.rows = this.rows.filter(r => r.state !== 'done');
        this.changed();
    }

    /** Removes a finished row. */
    remove(id: number): void {
        const row = this.find(id);
        if (row !== undefined && isFinal(row.state)) {
            this.rows = this.rows.filter(r => r !== row);
            this.changed();
        }
    }

    /**
     * Cancels every unfinished upload session of the queue with requests
     * that outlive the page, for a page that is going away.
     */
    abandon(): void {
        for (const row of this.rows) {
            if (isFinal(row.state)) {
                continue;
            }
            this.stop(row);
            row.state = 'cancelled';
            if (row.session !== null) {
                void this.env.transport.abort(row.session.id, true).catch(() => {});
            }
        }
        this.changed();
    }

    private find(id: number): Row<F> | undefined {
        return this.rows.find(r => r.id === id);
    }

    private changed(): void {
        this.view = null;
        for (const l of this.listeners) {
            l();
        }
    }

    /** Aborts the requests and timers of the row and ignores their answers. */
    private stop(row: Row<F>): void {
        row.epoch++;
        for (const c of row.controllers) {
            c.abort();
        }
        row.controllers.clear();
        for (const t of row.timers) {
            this.env.clearTimeout(t);
        }
        row.timers.clear();
    }

    private later(row: Row<F>, ms: number, fn: () => void): void {
        const id = this.env.setTimeout(() => {
            row.timers.delete(id);
            fn();
        }, ms);
        row.timers.add(id);
    }

    private inFlight(): number {
        let n = 0;
        for (const row of this.rows) {
            n += row.controllers.size;
        }
        return n;
    }

    /** Starts what the free request slots allow, in the order of the rows. */
    private pump(): void {
        const parallel = Math.max(1, this.env.parallel());
        let free = parallel - this.inFlight();
        let openSessions = 0;
        let ahead = false;
        for (const row of this.rows) {
            if (row.session !== null && !isFinal(row.state)) {
                openSessions++;
            }
            if (row.state !== 'uploading') {
                continue;
            }
            for (let i = 0; i < row.chunks.length && free > 0; i++) {
                if (row.chunks[i] === PENDING) {
                    this.startChunk(row, i);
                    free--;
                }
            }
            if (row.chunks.includes(PENDING) || row.chunks.includes(WAITING)) {
                ahead = true;
            } else if (row.chunks.every(c => c === DONE)) {
                this.startComplete(row);
            }
        }
        if (free <= 0 || ahead || this.creating || openSessions >= parallel) {
            return;
        }
        const now = this.env.now();
        if (this.rateHeldUntil !== null && now < this.rateHeldUntil) {
            return;
        }
        const next = this.rows.find(r => r.state === 'waiting' && (r.heldUntil === null || r.heldUntil <= now));
        if (next !== undefined) {
            this.startCreate(next);
        }
    }

    private startCreate(row: Row<F>): void {
        this.creating = true;
        row.heldUntil = null;
        row.limited = false;
        const epoch = row.epoch;
        const read = row.size === 0 ? Promise.resolve() : row.blob.slice(0, 1).arrayBuffer();
        read.then(() => this.prepareRow(row))
            .then(() => this.env.transport.create(this.createBody(row)))
            .then(
                created => {
                    this.creating = false;
                    if (row.epoch !== epoch || row.state === 'cancelled') {
                        void this.env.transport.abort(created.id, false).catch(() => {});
                        return;
                    }
                    this.env.pending.add(created.id);
                    row.session = { id: created.id, chunkSize: created.chunk_size, count: created.chunk_count };
                    row.chunks = new Uint8Array(created.chunk_count);
                    row.attempts = Array.from({ length: created.chunk_count }, () => 0);
                    row.samples = [{ at: this.env.now(), sent: 0 }];
                    if (row.state === 'waiting') {
                        row.state = 'uploading';
                    }
                    this.changed();
                },
                err => {
                    this.creating = false;
                    if (row.epoch !== epoch || row.state === 'cancelled') {
                        return;
                    }
                    if (err instanceof E2EPrepareError) {
                        this.fail(row, { kind: 'e2e', error: err.cause });
                        return;
                    }
                    const kind = classifyFailure(err);
                    if (isApiError(err, 'rate_limited')) {
                        this.holdRate(err.retryAfter === null ? RATE_LIMITED_WAIT_MS : err.retryAfter * 1000);
                    } else if (kind === 'limited') {
                        this.hold(row, LIMITED_WAIT_MS, true);
                    } else if (kind === 'retry' && row.createAttempts < MAX_RETRIES) {
                        row.createAttempts++;
                        this.hold(row, this.delay(row.createAttempts, err), false);
                    } else {
                        this.fail(row, this.errorOf(err, kind));
                    }
                }
            )
            .finally(() => this.pump());
    }

    /** Prepares the end-to-end form of an end-to-end row once. */
    private async prepareRow(row: Row<F>): Promise<void> {
        if (row.prepare === null || row.prepared !== null) {
            return;
        }
        try {
            row.prepared = await row.prepare(row.blob, row.fields.comment);
        } catch (e) {
            throw new E2EPrepareError(e);
        }
    }

    /**
     * Returns the body that creates the session of row. An end-to-end upload
     * sends the size of its ciphertext and its envelopes, and no name, type
     * or plain comment.
     */
    private createBody(row: Row<F>): CreateBody {
        if (row.prepared !== null) {
            const fields: BatchFields = { ...row.fields };
            delete fields.comment;
            return { ...fields, name: '', size: row.prepared.cipherSize, e2e: row.prepared.fields };
        }
        return {
            ...row.fields,
            name: row.name,
            size: row.size,
            content_type: row.type.length >= 3 ? row.type : 'application/octet-stream',
        };
    }

    /** Returns the body of the chunk index: the plain slice, encrypted for an end-to-end row. */
    private async chunkBody(row: Row<F>, start: number, end: number): Promise<ArrayBuffer> {
        const plain = await row.blob.slice(start, end).arrayBuffer();
        if (row.prepared === null) {
            return plain;
        }
        return row.prepared.encryptPart(new Uint8Array(plain), start);
    }

    private startChunk(row: Row<F>, index: number): void {
        const session = row.session as Session;
        row.chunks[index] = IN_FLIGHT;
        const controller = new AbortController();
        row.controllers.add(controller);
        const epoch = row.epoch;
        const start = index * session.chunkSize;
        const end = Math.min(row.size, start + session.chunkSize);
        this.chunkBody(row, start, end)
            .then(body => this.env.transport.putChunk(session.id, index, body, controller.signal))
            .then(
                () => {
                    if (row.epoch !== epoch) {
                        return;
                    }
                    row.chunks[index] = DONE;
                    row.sent += end - start;
                    this.sample(row);
                },
                err => {
                    if (row.epoch !== epoch) {
                        return;
                    }
                    const kind = classifyFailure(err);
                    if (kind === 'retry' && row.attempts[index] < MAX_RETRIES) {
                        row.attempts[index]++;
                        row.chunks[index] = WAITING;
                        this.later(row, this.delay(row.attempts[index], err), () => {
                            if (row.chunks[index] === WAITING) {
                                row.chunks[index] = PENDING;
                            }
                            this.pump();
                        });
                    } else {
                        row.chunks[index] = PENDING;
                        this.fail(row, this.errorOf(err, kind));
                    }
                }
            )
            .finally(() => {
                row.controllers.delete(controller);
                this.changed();
                this.pump();
            });
    }

    private startComplete(row: Row<F>): void {
        if (row.state === 'completing') {
            return;
        }
        const session = row.session as Session;
        row.state = 'completing';
        this.changed();
        const epoch = row.epoch;
        this.env.transport.complete(session.id).then(
            file => {
                if (row.epoch !== epoch) {
                    return;
                }
                this.finish(row, file);
            },
            err => {
                if (row.epoch !== epoch) {
                    return;
                }
                const kind = classifyFailure(err);
                if (kind === 'finalizing') {
                    row.finalizingSince ??= this.env.now();
                    this.pollFinalizing(row);
                } else if (kind === 'incomplete') {
                    row.state = 'uploading';
                    row.chunks.fill(WAITING);
                    this.env.transport.get(session.id).then(
                        s => {
                            if (row.epoch === epoch) {
                                this.markReceived(row, s.received_chunks);
                                this.changed();
                                this.pump();
                            }
                        },
                        e => {
                            if (row.epoch === epoch) {
                                this.fail(row, this.errorOf(e, classifyFailure(e)));
                            }
                        }
                    );
                } else if (kind === 'retry' && row.completeAttempts < MAX_RETRIES) {
                    row.completeAttempts++;
                    this.later(row, this.delay(row.completeAttempts, err), () => {
                        row.state = 'uploading';
                        this.startComplete(row);
                    });
                } else {
                    this.fail(row, this.errorOf(err, kind));
                }
            }
        );
    }

    /** Checks the state of a completing upload every 2 seconds for up to 130 seconds. */
    private pollFinalizing(row: Row<F>): void {
        const session = row.session as Session;
        const epoch = row.epoch;
        this.later(row, FINALIZING_POLL_MS, () => {
            this.env.transport.get(session.id).then(
                s => {
                    if (row.epoch !== epoch) {
                        return;
                    }
                    if (s.status === 'completed') {
                        row.state = 'uploading';
                        row.finalizingSince = null;
                        this.startComplete(row);
                    } else if (s.status === 'completing') {
                        if (this.env.now() - (row.finalizingSince ?? 0) >= FINALIZING_LIMIT_MS) {
                            this.fail(row, { kind: 'network' });
                        } else {
                            this.pollFinalizing(row);
                        }
                    } else {
                        this.fail(row, { kind: 'network' });
                    }
                },
                err => {
                    if (row.epoch !== epoch) {
                        return;
                    }
                    const kind = classifyFailure(err);
                    if (kind === 'retry' && this.env.now() - (row.finalizingSince ?? 0) < FINALIZING_LIMIT_MS) {
                        this.pollFinalizing(row);
                    } else {
                        this.fail(row, this.errorOf(err, kind));
                    }
                }
            );
        });
    }

    /** Keeps a waiting row from starting for ms; limited marks the limit of open uploads as the reason. */
    private hold(row: Row<F>, ms: number, limited: boolean): void {
        row.heldUntil = this.env.now() + ms;
        row.limited = limited;
        this.later(row, ms, () => {
            row.heldUntil = null;
            row.limited = false;
            this.changed();
            this.pump();
        });
        this.changed();
    }

    /**
     * Keeps every waiting row from creating its session for ms, after the
     * server refused the rate of new sessions.
     */
    private holdRate(ms: number): void {
        this.rateHeldUntil = this.env.now() + ms;
        if (this.rateTimer !== null) {
            this.env.clearTimeout(this.rateTimer);
        }
        this.rateTimer = this.env.setTimeout(() => {
            this.rateTimer = null;
            this.rateHeldUntil = null;
            this.changed();
            this.pump();
        }, ms);
        this.changed();
    }

    /** Starts the row again with a new session. */
    private restartSession(row: Row<F>): void {
        if (row.session !== null) {
            this.env.pending.remove(row.session.id);
        }
        row.session = null;
        row.chunks = new Uint8Array(0);
        row.attempts = [];
        row.sent = 0;
        row.state = 'waiting';
        this.changed();
        this.pump();
    }

    private markReceived(row: Row<F>, received: readonly number[]): void {
        const session = row.session as Session;
        const have = new Set(received);
        row.sent = 0;
        for (let i = 0; i < row.chunks.length; i++) {
            if (have.has(i)) {
                row.chunks[i] = DONE;
                row.sent += Math.min(row.size, (i + 1) * session.chunkSize) - i * session.chunkSize;
            } else {
                row.chunks[i] = PENDING;
            }
        }
    }

    private finish(row: Row<F>, file: F): void {
        this.stop(row);
        row.state = 'done';
        row.file = file;
        row.sent = row.size;
        if (row.session !== null) {
            this.env.pending.remove(row.session.id);
        }
        this.releaseLimited();
        this.changed();
        this.env.fileDone?.(file, row.prepared);
        this.pump();
    }

    private fail(row: Row<F>, error: RowError): void {
        this.stop(row);
        row.state = 'failed';
        row.error = error;
        if (row.session !== null && error.kind === 'gone') {
            this.env.pending.remove(row.session.id);
        }
        this.releaseLimited();
        this.changed();
        this.pump();
    }

    /** Lets the rows that wait for the limit of open uploads ask again. */
    private releaseLimited(): void {
        for (const row of this.rows) {
            if (row.state === 'waiting' && row.limited) {
                row.heldUntil = null;
                row.limited = false;
            }
        }
    }

    private delay(attempt: number, err: unknown): number {
        const retryAfter = (err as Partial<ApiError>).retryAfter ?? null;
        return retryDelayMs(attempt, retryAfter, () => this.env.random());
    }

    private errorOf(err: unknown, kind: FailureKind): RowError {
        switch (kind) {
            case 'retry':
                return { kind: 'network' };
            case 'unreadable':
                return { kind: 'unreadable' };
            case 'proxyTooLarge':
                return { kind: 'proxyTooLarge' };
            case 'gone':
                return { kind: 'gone', error: err as ApiError };
        }
        if (err !== null && typeof err === 'object' && 'code' in err && 'status' in err) {
            return { kind: 'api', error: err as ApiError };
        }
        return { kind: 'network' };
    }

    private sample(row: Row<F>): void {
        const now = this.env.now();
        row.samples.push({ at: now, sent: row.sent });
        while (row.samples.length > 2 && now - row.samples[1].at > SPEED_WINDOW_MS) {
            row.samples.shift();
        }
    }

    private speedOf(row: Row<F>): number | null {
        if (row.samples.length < 2) {
            return null;
        }
        const first = row.samples[0];
        const last = row.samples[row.samples.length - 1];
        const seconds = (last.at - first.at) / 1000;
        return seconds > 0 ? (last.sent - first.sent) / seconds : null;
    }

    private buildView(): QueueView<F> {
        let done = 0;
        let left = 0;
        let speed = 0;
        let known = false;
        const rateHeld = this.rateHeldUntil !== null;
        const rows = this.rows.map((row): RowView<F> => {
            const rowSpeed = row.state === 'uploading' ? this.speedOf(row) : null;
            if (row.state === 'done') {
                done++;
            }
            if (!isFinal(row.state)) {
                left += row.size - row.sent;
                if (rowSpeed !== null) {
                    speed += rowSpeed;
                    known = true;
                }
            }
            return {
                id: row.id,
                name: row.name,
                size: row.size,
                type: row.type,
                state: row.state,
                sent: row.sent,
                speed: rowSpeed,
                remaining: rowSpeed !== null && rowSpeed > 0 ? (row.size - row.sent) / rowSpeed : null,
                limited: row.state === 'waiting' && (row.limited || (rateHeld && row.session === null)),
                error: row.error,
                file: row.file,
                replaceFileId: row.fields.replace_file_id ?? null,
                e2e: row.prepared,
                encrypted: row.prepare !== null,
            };
        });
        return {
            rows,
            done,
            total: rows.length,
            remaining: known && speed > 0 ? left / speed : null,
            active: rows.some(r => !isFinal(r.state)),
            rateLimitedUntil: this.rateHeldUntil,
        };
    }
}
