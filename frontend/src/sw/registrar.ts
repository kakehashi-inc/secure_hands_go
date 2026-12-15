// Registration of the download Service Worker under Trusted Types.

/** The name of the Trusted Types policy that may create the worker's URL. */
export const POLICY_NAME = 'sh-sw';

/** How long a registration may take to activate. */
const ACTIVATION_TIMEOUT_MS = 5_000;

/** Where the worker script and its scope are, and what registers it. */
export interface WorkerEnvironment {
    trustedTypes: TrustedTypePolicyFactory | undefined;
    serviceWorker: ServiceWorkerContainer | undefined;
    scriptURL: string;
    scope: string;
}

/**
 * Registers the worker and waits until it is active. It returns null, after
 * logging the reason with console.error, when the worker cannot be used; the
 * caller then saves through a Blob.
 */
export type RegisterWorker = () => Promise<ServiceWorkerRegistration | null>;

/**
 * Returns the function that registers the worker of env. With Trusted Types,
 * the policy sh-sw is created here, once; it only lets env.scriptURL through
 * and throws a TypeError for any other URL. Without Trusted Types, the URL is
 * passed as a string.
 */
export function createWorkerRegistrar(env: WorkerEnvironment): RegisterWorker {
    let policy: TrustedTypePolicy | null = null;
    let policyError: unknown = null;
    if (env.trustedTypes !== undefined) {
        try {
            policy = env.trustedTypes.createPolicy(POLICY_NAME, {
                createScriptURL(input: string): string {
                    if (input !== env.scriptURL) {
                        throw new TypeError(`${POLICY_NAME} refuses the script URL ${input}`);
                    }
                    return input;
                },
            });
        } catch (e) {
            policyError = e;
        }
    }
    return async () => {
        try {
            if (policyError !== null) {
                throw policyError;
            }
            if (env.serviceWorker === undefined) {
                throw new Error('Service Workers are not available on this page');
            }
            const options = { scope: env.scope };
            const reg =
                policy !== null
                    ? await env.serviceWorker.register(policy.createScriptURL(env.scriptURL), options)
                    : await env.serviceWorker.register(env.scriptURL, options);
            await waitForActivation(reg, ACTIVATION_TIMEOUT_MS);
            return reg;
        } catch (e) {
            console.error('the download Service Worker cannot be used; saving through a Blob', e);
            return null;
        }
    };
}

/** Resolves when the newest worker of reg is activated, or rejects after timeoutMs. */
function waitForActivation(reg: ServiceWorkerRegistration, timeoutMs: number): Promise<void> {
    const worker = reg.installing ?? reg.waiting ?? reg.active;
    if (worker === null) {
        return Promise.reject(new Error('the registration has no worker'));
    }
    if (worker.state === 'activated') {
        return Promise.resolve();
    }
    return new Promise((resolve, reject) => {
        const done = (err?: Error): void => {
            clearTimeout(timer);
            worker.removeEventListener('statechange', onChange);
            if (err) {
                reject(err);
            } else {
                resolve();
            }
        };
        const onChange = (): void => {
            if (worker.state === 'activated') {
                done();
            } else if (worker.state === 'redundant') {
                done(new Error('the worker became redundant'));
            }
        };
        const timer = setTimeout(() => done(new Error('the worker did not activate in time')), timeoutMs);
        worker.addEventListener('statechange', onChange);
    });
}
