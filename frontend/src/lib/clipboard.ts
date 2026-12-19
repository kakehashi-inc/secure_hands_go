/** Writes text to the clipboard. It rejects where there is none to write to, as on a page without HTTPS. */
export async function copyText(text: string): Promise<void> {
    await navigator.clipboard.writeText(text);
}
