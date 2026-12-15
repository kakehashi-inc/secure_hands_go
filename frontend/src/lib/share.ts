// The links of a shared file and the mail that hands one over.

/** The kinds of link of a file: its download page, its direct download and its hotlink. */
export type LinkKind = 'page' | 'direct' | 'hotlink';

/**
 * Returns a mailto: URL without a recipient that opens a new mail with
 * subject and the lines of body (joined with CRLF).
 */
export function mailtoHref(subject: string, body: readonly string[]): string {
    return `mailto:?subject=${encodeURIComponent(subject)}&body=${encodeURIComponent(body.join('\r\n'))}`;
}

/** Joins the links of files with line breaks, leaving out the files without one. */
export function joinLinks(links: readonly (string | null)[]): { text: string; skipped: number } {
    const present = links.filter((l): l is string => l !== null && l !== '');
    return { text: present.join('\n'), skipped: links.length - present.length };
}
