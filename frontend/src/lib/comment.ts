// The comment of a received file: the rules by which the server stores it,
// so that the page counts and shows what will be kept.

/** A comment is at most this many code points. */
export const MAX_COMMENT = 1_000;

/** Line feed is the only control character a comment keeps. */
// eslint-disable-next-line no-control-regex -- the pattern finds the control characters to remove.
const CONTROL = /[\u0000-\u0009\u000b-\u001f\u007f-\u009f]/g;
/** The bidirectional embedding, override and isolate characters. */
const BIDI = /[\u202a-\u202e\u2066-\u2069]/g;

/**
 * Returns comment as the server stores it: NFC, CRLF and CR as LF, without
 * control characters other than LF and without bidirectional controls.
 */
export function normalizeComment(comment: string): string {
    return comment.normalize('NFC').replace(/\r\n?/g, '\n').replace(CONTROL, '').replace(BIDI, '');
}

/** Returns the number of code points of the stored form of comment. */
export function commentLength(comment: string): number {
    return [...normalizeComment(comment)].length;
}

/** Reports whether comment is within the limit once stored. */
export function commentFits(comment: string): boolean {
    return commentLength(comment) <= MAX_COMMENT;
}
