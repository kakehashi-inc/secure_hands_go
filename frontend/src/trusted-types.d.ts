// The parts of the Trusted Types API that the web interface uses; the DOM
// library of TypeScript does not declare them.

interface TrustedScriptURL {
    readonly __trustedScriptURL: unique symbol;
}

interface TrustedTypePolicyOptions {
    createScriptURL?: (input: string) => string;
}

interface TrustedTypePolicy {
    readonly name: string;
    createScriptURL(input: string): TrustedScriptURL;
}

interface TrustedTypePolicyFactory {
    createPolicy(name: string, options: TrustedTypePolicyOptions): TrustedTypePolicy;
}

interface Window {
    readonly trustedTypes?: TrustedTypePolicyFactory;
}

interface ServiceWorkerContainer {
    register(scriptURL: TrustedScriptURL, options?: RegistrationOptions): Promise<ServiceWorkerRegistration>;
}
