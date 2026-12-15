import { describe, expect, it, vi } from 'vitest';
import type { TabMessage } from './channel';
import {
    EventHub,
    RETRY_FIRST_MS,
    RETRY_MAX_MS,
    type ChannelLike,
    type EventSourceLike,
    type HubEnv,
    type HubHandlers,
} from './eventHub';

class FakeSource implements EventSourceLike {
    readyState = 0;
    onopen: ((ev: Event) => void) | null = null;
    onerror: ((ev: Event) => void) | null = null;
    closed = false;
    private listeners = new Map<string, ((ev: MessageEvent) => void)[]>();
    addEventListener(type: string, listener: (ev: MessageEvent) => void): void {
        this.listeners.set(type, [...(this.listeners.get(type) ?? []), listener]);
    }
    close(): void {
        this.closed = true;
        this.readyState = 2;
    }
    open(): void {
        this.readyState = 1;
        this.onopen?.(new Event('open'));
    }
    emit(type: string, data: string): void {
        for (const l of this.listeners.get(type) ?? []) {
            l(new MessageEvent(type, { data }));
        }
    }
    fail(): void {
        this.readyState = 2;
        this.onerror?.(new Event('error'));
    }
}

class FakeChannel implements ChannelLike {
    onmessage: ((ev: MessageEvent) => void) | null = null;
    posted: TabMessage[] = [];
    closed = false;
    postMessage(message: TabMessage): void {
        this.posted.push(message);
    }
    close(): void {
        this.closed = true;
    }
    receive(message: TabMessage): void {
        this.onmessage?.(new MessageEvent('message', { data: message }));
    }
}

interface Setup {
    hub: EventHub;
    sources: FakeSource[];
    channel: FakeChannel;
    handlers: { [K in keyof HubHandlers]: ReturnType<typeof vi.fn> };
    timers: { fn: () => void; ms: number }[];
    setVisible(v: boolean): void;
    grantLock(): Promise<void>;
    lockSignal(): AbortSignal | undefined;
    session: { result: 'valid' | 'ended' | 'unknown' };
}

function setup(opts: { locks: boolean; visible?: boolean }): Setup {
    const sources: FakeSource[] = [];
    const channel = new FakeChannel();
    const timers: { fn: () => void; ms: number }[] = [];
    let visible = opts.visible ?? true;
    let visibilityListener: (() => void) | null = null;
    let lockCallback: (() => Promise<void>) | null = null;
    let signal: AbortSignal | undefined;
    const session = { result: 'valid' as 'valid' | 'ended' | 'unknown' };
    const env: HubEnv = {
        url: '/api/v1/events',
        createEventSource: () => {
            const s = new FakeSource();
            sources.push(s);
            return s;
        },
        createChannel: () => channel,
        locks: opts.locks
            ? {
                  request(_name, options, callback) {
                      signal = options.signal;
                      lockCallback = callback;
                      return new Promise(() => {});
                  },
              }
            : null,
        visible: () => visible,
        onVisibilityChange(listener) {
            visibilityListener = listener;
            return () => {
                visibilityListener = null;
            };
        },
        checkSession: () => Promise.resolve(session.result),
        setTimeout(fn, ms) {
            timers.push({ fn, ms });
            return timers.length;
        },
        clearTimeout: () => {},
    };
    const handlers = { event: vi.fn(), connected: vi.fn(), ended: vi.fn() };
    const hub = new EventHub(env, handlers);
    hub.start();
    return {
        hub,
        sources,
        channel,
        handlers,
        timers,
        session,
        setVisible(v) {
            visible = v;
            visibilityListener?.();
        },
        async grantLock() {
            void lockCallback?.();
            await Promise.resolve();
        },
        lockSignal: () => signal,
    };
}

const flush = () => new Promise(resolve => setTimeout(resolve, 0));

describe('EventHub without Web Locks', () => {
    it('connects a visible tab and passes the notifications on', () => {
        const s = setup({ locks: false });
        expect(s.sources).toHaveLength(1);
        s.sources[0].open();
        expect(s.handlers.connected).toHaveBeenCalledTimes(1);
        s.sources[0].emit('user.changed', '{"id":3}');
        expect(s.handlers.event).toHaveBeenCalledWith('user.changed', { id: 3 });
        s.sources[0].emit('resync', 'not json');
        expect(s.handlers.event).toHaveBeenCalledWith('resync', {});
        expect(s.channel.posted).toEqual([]);
    });

    it('holds a stream only while the tab is visible', () => {
        const s = setup({ locks: false, visible: false });
        expect(s.sources).toHaveLength(0);
        s.setVisible(true);
        expect(s.sources).toHaveLength(1);
        s.setVisible(false);
        expect(s.sources[0].closed).toBe(true);
        expect(s.hub.connected).toBe(false);
        s.setVisible(true);
        expect(s.sources).toHaveLength(2);
    });

    it('retries a closed stream with a growing wait after checking the session', async () => {
        const s = setup({ locks: false });
        s.sources[0].fail();
        await flush();
        expect(s.timers.map(t => t.ms)).toEqual([RETRY_FIRST_MS]);
        s.timers[0].fn();
        expect(s.sources).toHaveLength(2);
        s.sources[1].fail();
        await flush();
        expect(s.timers[1].ms).toBe(RETRY_FIRST_MS * 2);
        for (let i = 2; i < 8; i++) {
            s.timers[i - 1].fn();
            s.sources[i].fail();
            await flush();
        }
        expect(s.timers.at(-1)?.ms).toBe(RETRY_MAX_MS);
        expect(s.handlers.ended).not.toHaveBeenCalled();
    });

    it('starts the waits again after a stream opens', async () => {
        const s = setup({ locks: false });
        s.sources[0].fail();
        await flush();
        s.timers[0].fn();
        s.sources[1].open();
        s.sources[1].fail();
        await flush();
        expect(s.timers[1].ms).toBe(RETRY_FIRST_MS);
    });

    it('reports the end of the session instead of retrying', async () => {
        const s = setup({ locks: false });
        s.session.result = 'ended';
        s.sources[0].fail();
        await flush();
        expect(s.handlers.ended).toHaveBeenCalledTimes(1);
        expect(s.timers).toHaveLength(0);
    });

    it('leaves a stream that the browser reconnects by itself', async () => {
        const s = setup({ locks: false });
        s.sources[0].readyState = 0;
        s.sources[0].onerror?.(new Event('error'));
        await flush();
        expect(s.timers).toHaveLength(0);
        expect(s.sources[0].closed).toBe(false);
    });
});

describe('EventHub with Web Locks', () => {
    it('connects only after it holds the lock and relays to the other tabs', async () => {
        const s = setup({ locks: true });
        expect(s.sources).toHaveLength(0);
        await s.grantLock();
        expect(s.sources).toHaveLength(1);
        s.sources[0].open();
        s.sources[0].emit('api_key.changed', '{"id":7}');
        expect(s.channel.posted).toEqual([
            { type: 'connected' },
            { type: 'event', kind: 'api_key.changed', data: { id: 7 } },
        ]);
        expect(s.handlers.event).toHaveBeenCalledWith('api_key.changed', { id: 7 });
    });

    it('receives the notifications of the tab that holds the stream', () => {
        const s = setup({ locks: true });
        s.channel.receive({ type: 'connected' });
        s.channel.receive({ type: 'event', kind: 'group.changed', data: { id: 2 } });
        expect(s.handlers.connected).toHaveBeenCalledTimes(1);
        expect(s.handlers.event).toHaveBeenCalledWith('group.changed', { id: 2 });
        expect(s.sources).toHaveLength(0);
    });

    it('ends the session on a logout in another tab', () => {
        const s = setup({ locks: true });
        s.channel.receive({ type: 'logout' });
        expect(s.handlers.ended).toHaveBeenCalledTimes(1);
    });

    it('releases the lock, the stream and the channel on stop', async () => {
        const s = setup({ locks: true });
        await s.grantLock();
        s.hub.stop();
        expect(s.sources[0].closed).toBe(true);
        expect(s.lockSignal()?.aborted).toBe(true);
        expect(s.channel.closed).toBe(true);
        s.channel.receive({ type: 'logout' });
        expect(s.handlers.ended).not.toHaveBeenCalled();
    });
});
