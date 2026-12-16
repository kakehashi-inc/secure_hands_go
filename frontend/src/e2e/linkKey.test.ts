import { describe, expect, it } from 'vitest';
import { encodeLinkKey } from '../crypto/envelope';
import {
    captureLinkKey,
    LINK_KEY_EVENT,
    LINK_KEY_STATE,
    linkWithKey,
    readLinkKey,
    watchLinkKey,
    type LinkKeyEnv,
} from './linkKey';

/** A location and history whose replaceState updates both, as a browser does. */
function browser(path: string, hash: string, state: unknown = null) {
    const env = {
        location: { pathname: path, search: '?x=1', hash },
        history: {
            state,
            replaceState(next: unknown, _unused: string, url?: string | URL | null) {
                env.history.state = next;
                env.location.hash = '';
                env.replaced = String(url);
            },
        },
        replaced: null as string | null,
    };
    return env as typeof env & LinkKeyEnv;
}

const key = new Uint8Array(32).map((_, i) => i);
const encoded = encodeLinkKey(key);

describe('captureLinkKey', () => {
    it('moves the key into history.state and keeps the router state', () => {
        const env = browser('/share/s/abc', `#k=${encoded}`, { idx: 0, key: 'r' });
        captureLinkKey(env, '/share');
        expect(env.replaced).toBe('/share/s/abc?x=1');
        expect(env.history.state).toEqual({ idx: 0, key: 'r', [LINK_KEY_STATE]: encoded });
        expect(readLinkKey(env.history)).toEqual({ key });
    });

    it('keeps the key for a reload, where the address has no fragment', () => {
        const env = browser('/s/abc', '', { [LINK_KEY_STATE]: encoded });
        captureLinkKey(env, '');
        expect(env.replaced).toBeNull();
        expect(readLinkKey(env.history)).toEqual({ key });
    });

    it('removes a cut key from the address and reports it as malformed', () => {
        const env = browser('/s/abc', `#k=${encoded.slice(0, 20)}`);
        captureLinkKey(env, '');
        expect(env.replaced).toBe('/s/abc?x=1');
        expect(readLinkKey(env.history)).toEqual({ problem: 'malformed' });
    });

    it('leaves other pages and fragments alone', () => {
        for (const [path, hash] of [
            ['/files/1', `#k=${encoded}`],
            ['/s/abc', '#sw-probe'],
            ['/share/s/abc', `#k=${encoded}`],
        ]) {
            const env = browser(path, hash);
            captureLinkKey(env, '/other');
            expect(env.replaced).toBeNull();
        }
        expect(readLinkKey({ state: null })).toEqual({ problem: 'missing' });
    });
});

describe('watchLinkKey', () => {
    it('moves a key that arrives without a reload out of the address and tells the page', () => {
        const env = browser('/s/abc', `#k=${encoded}`);
        const listeners = new Map<string, () => void>();
        const events: string[] = [];
        const win = Object.assign(env, {
            addEventListener: (type: string, fn: () => void) => listeners.set(type, fn),
            dispatchEvent: (e: Event) => (events.push(e.type), true),
        }) as unknown as typeof env & Pick<Window, 'addEventListener' | 'dispatchEvent'>;
        watchLinkKey(win, '');
        expect(env.replaced).toBe('/s/abc?x=1');
        expect(events).toEqual([]);

        const other = new Uint8Array(32).fill(9);
        env.location.hash = `#k=${encodeLinkKey(other)}`;
        listeners.get('hashchange')?.();
        expect(env.location.hash).toBe('');
        expect(readLinkKey(env.history)).toEqual({ key: other });
        expect(events).toEqual([LINK_KEY_EVENT]);

        // Another fragment changes nothing.
        env.location.hash = '#top';
        listeners.get('hashchange')?.();
        expect(events).toEqual([LINK_KEY_EVENT]);
        expect(readLinkKey(env.history)).toEqual({ key: other });
    });
});

describe('linkWithKey', () => {
    it('puts the key after the share URL', () => {
        expect(linkWithKey('https://x.test/s/t', encoded)).toBe(`https://x.test/s/t#k=${encoded}`);
        expect(linkWithKey('https://x.test/s/t#old', encoded)).toBe(`https://x.test/s/t#k=${encoded}`);
    });
});
