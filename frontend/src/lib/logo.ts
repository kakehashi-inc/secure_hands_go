// The checks of a logo image before it is uploaded; the server checks it again.

/** The largest logo, in bytes (512 KiB). */
export const MAX_LOGO_BYTES = 524_288;

/** The image types that a logo may have. */
export const LOGO_TYPES: readonly string[] = ['image/png', 'image/webp'];

/** Returns why file cannot be a logo, or null: only PNG and WebP up to 512 KiB. */
export function logoProblem(file: { type: string; size: number }): 'type' | 'size' | null {
    if (!LOGO_TYPES.includes(file.type)) {
        return 'type';
    }
    return file.size > MAX_LOGO_BYTES ? 'size' : null;
}
