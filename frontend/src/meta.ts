/**
 * Returns the content of <meta name="name"> that the server put in the page,
 * or null (also outside a browser, as in the unit tests).
 */
export function readMeta(name: string): string | null {
    if (typeof document === 'undefined') {
        return null;
    }
    return document.querySelector(`meta[name="${name}"]`)?.getAttribute('content') ?? null;
}
