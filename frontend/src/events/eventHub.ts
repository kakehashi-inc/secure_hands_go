// The change notifications of the server (GET /api/v1/events) for the pages
// after login. With Web Locks one tab of the browser holds the stream and
// passes the notifications to the other tabs over the BroadcastChannel; the
// next tab takes the lock when that tab closes. Without Web Locks (sites on
// plain HTTP) each tab holds a stream only while it is visible.
import { EVENTS_CHANNEL, type TabMessage } from './channel';

/** The kinds of notifications the server sends. */
export const EVENT_KINDS = [
    'file.changed',
    'request.changed',
    'user.changed',
    'group.changed',
    'api_key.changed',
    'me.changed',
    'settings.changed',
    'session.revoked',
    'resync',
] as const;

/** The first wait before a new stream after one that failed, in milliseconds. */
export const RETRY_FIRST_MS = 5_000;
/** The longest wait before a new stream. */
export const RETRY_MAX_MS = 60_000;

/** The parts of EventSource that the hub uses. */
export interface EventSourceLike {
    readonly readyState: number;
    onopen: ((ev: Event) => void) | null;
    onerror: ((ev: Event) => void) | null;
    addEventListener(type: string, listener: (ev: MessageEvent) => void): void;
    close(): void;
}

/** The parts of BroadcastChannel that the hub uses. */
export interface ChannelLike {
    onmessage: ((ev: MessageEvent) => void) | null;
    postMessage(message: TabMessage): void;
    close(): void;
}

/** The parts of the LockManager that the hub uses. */
export interface LocksLike {
    request(name: string, options: { signal: AbortSignal }, callback: () => Promise<void>): Promise<unknown>;
}

/** What the hub needs from the browser; tests give their own. */
export interface HubEnv {
    url: string;
    createEventSource(url: string): EventSourceLike;
    createChannel(): ChannelLike | null;
    /** The Web Locks of the browser, or null without them. */
    locks: LocksLike | null;
    /** Reports whether the page is visible. */
    visible(): boolean;
    onVisibilityChange(listener: () => void): () => void;
    /** Tells whether the session still exists after a stream failed. */
    checkSession(): Promise<'valid' | 'ended' | 'unknown'>;
    setTimeout(fn: () => void, ms: number): number;
    clearTimeout(id: number): void;
}

/** What the page does with the notifications. */
export interface HubHandlers {
    /** A notification arrived (from the own stream or from the tab that holds it). */
    event(kind: string, data: unknown): void;
    /** A stream opened: the page reads again what it shows. */
    connected(): void;
    /** The session ended: by logout in another tab or on the server. */
    ended(): void;
}

/** The readyState of a closed EventSource. */
const CLOSED = 2;

function parseData(text: unknown): unknown {
    if (typeof text !== 'string') {
        return {};
    }
    try {
        return JSON.parse(text);
    } catch {
        return {};
    }
}

/** Connects the page to the change notifications; start() once, stop() to leave. */
export class EventHub {
    private readonly env: HubEnv;
    private readonly handlers: HubHandlers;
    private source: EventSourceLike | null = null;
    private channel: ChannelLike | null = null;
    private lockAbort: AbortController | null = null;
    private releaseLock: (() => void) | null = null;
    private leading = false;
    private retryTimer: number | null = null;
    private failures = 0;
    private stopped = false;
    private removeVisibility: (() => void) | null = null;

    constructor(env: HubEnv, handlers: HubHandlers) {
        this.env = env;
        this.handlers = handlers;
    }

    start(): void {
        this.channel = this.env.createChannel();
        if (this.channel !== null) {
            this.channel.onmessage = ev => this.onTabMessage(ev.data as TabMessage);
        }
        if (this.env.locks !== null) {
            this.lockAbort = new AbortController();
            this.env.locks
                .request(EVENTS_CHANNEL, { signal: this.lockAbort.signal }, () => {
                    if (this.stopped) {
                        return Promise.resolve();
                    }
                    this.leading = true;
                    this.connect();
                    return new Promise<void>(resolve => {
                        this.releaseLock = resolve;
                    });
                })
                .catch(() => {
                    // Aborted by stop() while waiting for the lock.
                });
            return;
        }
        this.removeVisibility = this.env.onVisibilityChange(() => this.onVisibility());
        if (this.env.visible()) {
            this.connect();
        }
    }

    stop(): void {
        this.stopped = true;
        this.closeSource();
        this.clearRetry();
        this.lockAbort?.abort();
        this.releaseLock?.();
        this.releaseLock = null;
        this.leading = false;
        this.removeVisibility?.();
        this.removeVisibility = null;
        this.channel?.close();
        this.channel = null;
    }

    /** Reports whether this tab holds the stream. */
    get connected(): boolean {
        return this.source !== null;
    }

    private onVisibility(): void {
        if (this.stopped) {
            return;
        }
        if (this.env.visible()) {
            this.failures = 0;
            this.clearRetry();
            if (this.source === null) {
                this.connect();
            }
        } else {
            this.clearRetry();
            this.closeSource();
        }
    }

    private onTabMessage(msg: TabMessage): void {
        if (this.stopped || typeof msg !== 'object' || msg === null) {
            return;
        }
        switch (msg.type) {
            case 'event':
                this.handlers.event(msg.kind, msg.data);
                break;
            case 'connected':
                this.handlers.connected();
                break;
            case 'logout':
                this.handlers.ended();
                break;
        }
    }

    private connect(): void {
        if (this.stopped) {
            return;
        }
        const source = this.env.createEventSource(this.env.url);
        this.source = source;
        source.onopen = () => {
            this.failures = 0;
            this.handlers.connected();
            if (this.leading) {
                this.channel?.postMessage({ type: 'connected' });
            }
        };
        for (const kind of EVENT_KINDS) {
            source.addEventListener(kind, ev => {
                const data = parseData(ev.data);
                this.handlers.event(kind, data);
                if (this.leading) {
                    this.channel?.postMessage({ type: 'event', kind, data });
                }
            });
        }
        // The browser connects again by itself after a dropped stream; a
        // closed stream (an error status) is retried here, after checking
        // the session.
        source.onerror = () => {
            if (source.readyState === CLOSED && this.source === source) {
                this.closeSource();
                this.retryLater();
            }
        };
    }

    private retryLater(): void {
        const delay = Math.min(RETRY_FIRST_MS * 2 ** this.failures, RETRY_MAX_MS);
        this.failures++;
        void this.env.checkSession().then(result => {
            if (this.stopped) {
                return;
            }
            if (result === 'ended') {
                this.handlers.ended();
                return;
            }
            this.clearRetry();
            this.retryTimer = this.env.setTimeout(() => {
                this.retryTimer = null;
                if (this.source === null && (this.leading || this.env.visible())) {
                    this.connect();
                }
            }, delay);
        });
    }

    private clearRetry(): void {
        if (this.retryTimer !== null) {
            this.env.clearTimeout(this.retryTimer);
            this.retryTimer = null;
        }
    }

    private closeSource(): void {
        this.source?.close();
        this.source = null;
    }
}
