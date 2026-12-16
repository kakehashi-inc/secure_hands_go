// The part of the File System Access API that the web interface uses; the
// DOM library of TypeScript does not declare it.

interface SaveFilePickerOptions {
    suggestedName?: string;
}

interface Window {
    /** Present in Chromium-based browsers only. */
    showSaveFilePicker?: (options?: SaveFilePickerOptions) => Promise<FileSystemFileHandle>;
}
