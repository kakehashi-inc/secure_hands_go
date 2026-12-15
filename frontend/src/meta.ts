/** Returns the content of <meta name="name"> that the server put in the page, or null. */
export function readMeta(name: string): string | null {
    return document.querySelector(`meta[name="${name}"]`)?.getAttribute('content') ?? null;
}
