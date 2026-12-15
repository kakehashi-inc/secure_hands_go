// The names of pasted files: "pasted-image-YYYYMMDD-HHmmss.png" and
// "pasted-text-YYYYMMDD-HHmmss.txt", with "-2", "-3" for more in the same
// second.

/** The extensions of pasted images by type; other types get "bin". */
const IMAGE_EXTENSIONS: Readonly<Record<string, string>> = {
    'image/png': 'png',
    'image/jpeg': 'jpg',
    'image/gif': 'gif',
    'image/webp': 'webp',
};

/** Returns the extension of a pasted image of type. */
export function pastedImageExtension(type: string): string {
    return IMAGE_EXTENSIONS[type] ?? 'bin';
}

/** Reports whether name is the name that browsers give a pasted image ("image.png"). */
export function isBrowserImageName(name: string): boolean {
    return /^image\.[A-Za-z0-9]+$/.test(name);
}

/** Names pasted files; it remembers the stamps it used to number repeats. */
export class PasteNamer {
    private lastStamp = '';
    private count = 0;

    /** Returns "<prefix>-<stamp>.<ext>", or with "-2", "-3" when stamp repeats. */
    name(prefix: 'pasted-image' | 'pasted-text', stamp: string, ext: string): string {
        if (stamp === this.lastStamp) {
            this.count++;
        } else {
            this.lastStamp = stamp;
            this.count = 1;
        }
        return this.count === 1 ? `${prefix}-${stamp}.${ext}` : `${prefix}-${stamp}-${this.count}.${ext}`;
    }
}
