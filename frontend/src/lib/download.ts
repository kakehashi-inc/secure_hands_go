// Saving data that the page holds as a file of the browser.

/** How long the URL of a saved blob stays valid, in milliseconds. */
const BLOB_URL_MS = 10_000;

/** Hands blob to the browser as a download named name. */
export function saveBlob(blob: Blob, name: string): void {
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = name;
    a.hidden = true;
    document.body.append(a);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(url), BLOB_URL_MS);
}
