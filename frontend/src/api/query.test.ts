import { afterEach, describe, expect, it } from 'vitest';
import { clearQueries, invalidate, keyMatches, queryState, setQueryData, watchQuery } from './query';

/** A fetcher whose answers the test gives. */
function deferredFetcher<T>() {
    const calls: { resolve: (v: T) => void; reject: (e: unknown) => void }[] = [];
    const fetcher = () =>
        new Promise<T>((resolve, reject) => {
            calls.push({ resolve, reject });
        });
    return { fetcher, calls };
}

const tick = () => new Promise(resolve => setTimeout(resolve, 0));

afterEach(() => clearQueries());

describe('keyMatches', () => {
    it('matches the key itself and the keys under it', () => {
        expect(keyMatches('users', 'users')).toBe(true);
        expect(keyMatches('users/3', 'users')).toBe(true);
        expect(keyMatches('users?q=a', 'users')).toBe(true);
        expect(keyMatches('users/3/sessions', 'users/3')).toBe(true);
    });

    it('does not match other keys that start with the same letters', () => {
        expect(keyMatches('users-x', 'users')).toBe(false);
        expect(keyMatches('me/groups', 'me/group')).toBe(false);
        expect(keyMatches('me', 'me/groups')).toBe(false);
    });
});

describe('watchQuery', () => {
    it('reads the key for the first listener and shares the answer', async () => {
        const { fetcher, calls } = deferredFetcher<string>();
        let changes = 0;
        const stop1 = watchQuery('k', fetcher, () => changes++);
        const stop2 = watchQuery('k', fetcher, () => changes++);
        expect(calls).toHaveLength(1);
        expect(queryState('k')).toMatchObject({ loading: true, fetching: true, data: undefined });
        calls[0].resolve('a');
        await tick();
        expect(queryState('k')).toMatchObject({ data: 'a', loading: false, fetching: false, error: undefined });
        expect(changes).toBeGreaterThan(0);
        stop1();
        stop2();
    });

    it('reads again when the key is shown again and keeps the old answer meanwhile', async () => {
        const { fetcher, calls } = deferredFetcher<string>();
        const stop = watchQuery('k', fetcher, () => {});
        calls[0].resolve('a');
        await tick();
        stop();
        const stop2 = watchQuery('k', fetcher, () => {});
        expect(calls).toHaveLength(2);
        expect(queryState('k')).toMatchObject({ data: 'a', loading: false, fetching: true });
        calls[1].resolve('b');
        await tick();
        expect(queryState('k').data).toBe('b');
        stop2();
    });

    it('keeps the error and the earlier data', async () => {
        const { fetcher, calls } = deferredFetcher<string>();
        const stop = watchQuery('k', fetcher, () => {});
        calls[0].resolve('a');
        await tick();
        invalidate('k');
        calls[1].reject(new Error('down'));
        await tick();
        expect(queryState('k')).toMatchObject({ data: 'a', fetching: false });
        expect(queryState('k').error).toBeInstanceOf(Error);
        stop();
    });

    it('ignores the answer of a read that a newer read replaced', async () => {
        const { fetcher, calls } = deferredFetcher<string>();
        const stop = watchQuery('k', fetcher, () => {});
        invalidate('k');
        calls[1].resolve('new');
        await tick();
        calls[0].resolve('old');
        await tick();
        expect(queryState('k').data).toBe('new');
        stop();
    });
});

describe('invalidate', () => {
    it('reads the shown keys under the prefix and drops the others', async () => {
        const users = deferredFetcher<string>();
        const user3 = deferredFetcher<string>();
        const groups = deferredFetcher<string>();
        const stopUsers = watchQuery('users?q=', users.fetcher, () => {});
        const stopGroups = watchQuery('groups', groups.fetcher, () => {});
        watchQuery('users/3', user3.fetcher, () => {})();
        user3.calls[0].resolve('u3');
        await tick();
        invalidate('users');
        expect(users.calls).toHaveLength(2);
        expect(groups.calls).toHaveLength(1);
        expect(queryState('users/3').data).toBeUndefined();
        stopUsers();
        stopGroups();
    });

    it('reads every shown key without a prefix', () => {
        const a = deferredFetcher<string>();
        const b = deferredFetcher<string>();
        const stopA = watchQuery('a', a.fetcher, () => {});
        const stopB = watchQuery('b', b.fetcher, () => {});
        invalidate();
        expect(a.calls).toHaveLength(2);
        expect(b.calls).toHaveLength(2);
        stopA();
        stopB();
    });
});

describe('setQueryData', () => {
    it('replaces the data and wins over a read under way', async () => {
        const { fetcher, calls } = deferredFetcher<string>();
        const stop = watchQuery('me', fetcher, () => {});
        setQueryData('me', 'set');
        expect(queryState('me')).toMatchObject({ data: 'set', loading: false, fetching: false });
        calls[0].resolve('read');
        await tick();
        expect(queryState('me').data).toBe('set');
        stop();
    });

    it('does nothing for a key that is not kept', () => {
        setQueryData('none', 1);
        expect(queryState('none').data).toBeUndefined();
    });
});
