import { afterEach, describe, expect, it, vi } from 'vitest';
import { POLICY_NAME, createWorkerRegistrar } from './registrar';

const SCRIPT = '/share/_sw/download.js';
const SCOPE = '/share/_sw/dl/';

/** A worker that is already active. */
function activeRegistration(): ServiceWorkerRegistration {
    const worker = { state: 'activated', addEventListener: vi.fn(), removeEventListener: vi.fn() };
    return { installing: null, waiting: null, active: worker } as unknown as ServiceWorkerRegistration;
}

/** A container whose register records its arguments. */
function container(result: () => Promise<ServiceWorkerRegistration>) {
    const register = vi.fn((url: unknown, options: unknown) => {
        void url;
        void options;
        return result();
    });
    return { register, container: { register } as unknown as ServiceWorkerContainer };
}

/** A Trusted Types factory that wraps values the policy returns. */
function trustedTypes() {
    const policies: { name: string; createScriptURL: (input: string) => string }[] = [];
    const factory = {
        createPolicy(name: string, options: { createScriptURL?: (input: string) => string }) {
            const create = options.createScriptURL ?? (() => '');
            policies.push({ name, createScriptURL: create });
            return { name, createScriptURL: (input: string) => ({ trusted: create(input) }) };
        },
    } as unknown as TrustedTypePolicyFactory;
    return { factory, policies };
}

afterEach(() => {
    vi.restoreAllMocks();
});

describe('createWorkerRegistrar', () => {
    it('registers through the sh-sw policy when Trusted Types exist', async () => {
        const tt = trustedTypes();
        const sw = container(async () => activeRegistration());
        const register = createWorkerRegistrar({
            trustedTypes: tt.factory,
            serviceWorker: sw.container,
            scriptURL: SCRIPT,
            scope: SCOPE,
        });
        expect(tt.policies.map(p => p.name)).toEqual([POLICY_NAME]);
        expect(await register()).not.toBeNull();
        expect(sw.register).toHaveBeenCalledWith({ trusted: SCRIPT }, { scope: SCOPE });
        // The policy is created once, however often the worker is registered.
        await register();
        expect(tt.policies).toHaveLength(1);
    });

    it('lets only the worker script through the policy', () => {
        const tt = trustedTypes();
        createWorkerRegistrar({ trustedTypes: tt.factory, serviceWorker: undefined, scriptURL: SCRIPT, scope: SCOPE });
        const create = tt.policies[0].createScriptURL;
        expect(create(SCRIPT)).toBe(SCRIPT);
        for (const other of ['/_sw/download.js', `${SCRIPT}?x`, 'https://example.org/share/_sw/download.js', '']) {
            expect(() => create(other), other).toThrow(TypeError);
        }
    });

    it('registers the string when Trusted Types do not exist', async () => {
        const sw = container(async () => activeRegistration());
        const register = createWorkerRegistrar({
            trustedTypes: undefined,
            serviceWorker: sw.container,
            scriptURL: SCRIPT,
            scope: SCOPE,
        });
        expect(await register()).not.toBeNull();
        expect(sw.register).toHaveBeenCalledWith(SCRIPT, { scope: SCOPE });
    });

    it('returns null and logs when the worker cannot be used', async () => {
        const log = vi.spyOn(console, 'error').mockImplementation(() => {});
        const failing = {
            createPolicy() {
                throw new TypeError('policy exists');
            },
        } as unknown as TrustedTypePolicyFactory;
        const cases = [
            createWorkerRegistrar({ trustedTypes: failing, serviceWorker: undefined, scriptURL: SCRIPT, scope: SCOPE }),
            createWorkerRegistrar({
                trustedTypes: undefined,
                serviceWorker: undefined,
                scriptURL: SCRIPT,
                scope: SCOPE,
            }),
            createWorkerRegistrar({
                trustedTypes: undefined,
                serviceWorker: container(() => Promise.reject(new Error('blocked'))).container,
                scriptURL: SCRIPT,
                scope: SCOPE,
            }),
        ];
        for (const register of cases) {
            expect(await register()).toBeNull();
        }
        expect(log).toHaveBeenCalledTimes(cases.length);
    });

    it('waits for the worker to activate', async () => {
        const listeners: (() => void)[] = [];
        const worker = {
            state: 'installing',
            addEventListener: (_: string, f: () => void) => listeners.push(f),
            removeEventListener: vi.fn(),
        };
        const reg = { installing: worker, waiting: null, active: null } as unknown as ServiceWorkerRegistration;
        const register = createWorkerRegistrar({
            trustedTypes: undefined,
            serviceWorker: container(async () => reg).container,
            scriptURL: SCRIPT,
            scope: SCOPE,
        });
        const result = register();
        await Promise.resolve();
        await Promise.resolve();
        worker.state = 'activated';
        listeners.forEach(f => f());
        expect(await result).toBe(reg);
    });
});
