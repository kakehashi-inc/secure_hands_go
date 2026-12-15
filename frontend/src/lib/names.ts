// The limits of the names that the forms check before they send them, and
// the reading of lists of email addresses.

/** The longest display name of a user. */
export const MAX_DISPLAY_NAME = 100;

/** The longest group name. */
export const MAX_GROUP_NAME = 64;

/** The longest group description. */
export const MAX_GROUP_DESCRIPTION = 500;

/** Reports whether name is a display name that the server accepts after trimming. */
export function validDisplayName(name: string): boolean {
    const n = name.trim().length;
    return n >= 1 && n <= MAX_DISPLAY_NAME;
}

/** Returns the distinct email addresses of text, separated by line breaks, commas or spaces. */
export function splitEmails(text: string): string[] {
    return [...new Set(text.split(/[\s,]+/).filter(Boolean))];
}
