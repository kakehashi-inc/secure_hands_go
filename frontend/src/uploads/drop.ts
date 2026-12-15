// The files of a drop, without the folders that it contained.

/** The part of DataTransferItem that a drop needs. */
export interface DropItem {
    kind: string;
    getAsFile(): File | null;
    webkitGetAsEntry?(): { isDirectory: boolean } | null;
}

/**
 * Returns the files of the items of a drop and how many folders it left
 * out. Items that are not files (text, links) are ignored.
 */
export function collectDropped(items: ArrayLike<DropItem>): { files: File[]; folders: number } {
    const files: File[] = [];
    let folders = 0;
    for (const item of Array.from(items)) {
        if (item.kind !== 'file') {
            continue;
        }
        const entry = item.webkitGetAsEntry?.() ?? null;
        if (entry?.isDirectory) {
            folders++;
            continue;
        }
        const file = item.getAsFile();
        if (file !== null) {
            files.push(file);
        }
    }
    return { files, folders };
}
