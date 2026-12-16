import { sitePath } from '../basePath';

/** The URL paths (without the base path) of the license texts that the server serves. */
export const LEGAL_TEXT_PATHS = {
    license: '/legal/LICENSE.txt',
    notice: '/legal/NOTICE.txt',
    thirdParty: '/legal/THIRD_PARTY_LICENSES.txt',
} as const;

/**
 * Reads one of the license texts (a path of LEGAL_TEXT_PATHS) from the
 * server; rejects when the answer is not 200.
 */
export async function readLegalText(path: string, signal: AbortSignal): Promise<string> {
    const res = await fetch(sitePath(path), { signal, credentials: 'same-origin', cache: 'no-cache' });
    if (!res.ok) {
        throw new Error(`${path}: HTTP ${res.status}`);
    }
    return res.text();
}

/** The product name and the copyright lines of the first paragraph of NOTICE. */
export interface NoticeHeading {
    product: string;
    copyright: string[];
}

/** One component of THIRD_PARTY_LICENSES.txt. */
export interface ThirdPartyComponent {
    name: string;
    /** The SPDX expression of its license. */
    license: string;
    /** Its license files: each "File: <path>" line followed by the text of the file. */
    text: string;
}

/** The line before each component of THIRD_PARTY_LICENSES.txt. */
const SEPARATOR = '='.repeat(80);

const LICENSE_PREFIX = 'License: ';

/** Returns text with LF line ends. */
function lf(text: string): string {
    return text.replace(/\r\n?/g, '\n');
}

/**
 * Reads the first paragraph of NOTICE (up to the first blank line): its
 * first line is the product name and the other lines are the copyright
 * lines. Returns null when the paragraph has no line.
 */
export function parseNoticeHeading(notice: string): NoticeHeading | null {
    const lines: string[] = [];
    for (const line of lf(notice).trimStart().split('\n')) {
        if (line.trim() === '') {
            break;
        }
        lines.push(line.trim());
    }
    const [product, ...copyright] = lines;
    return product === undefined ? null : { product, copyright };
}

/**
 * Splits THIRD_PARTY_LICENSES.txt into its components. Each component starts
 * after a line of 80 "=" with its name, then "License: <SPDX expression>",
 * then its license files; the heading before the first such line is left
 * out. Returns null when a part after a separator does not have this form,
 * or when there is no component.
 */
export function parseThirdPartyLicenses(text: string): ThirdPartyComponent[] | null {
    const parts = lf(text).split(`\n${SEPARATOR}\n`).slice(1);
    if (parts.length === 0) {
        return null;
    }
    const components: ThirdPartyComponent[] = [];
    for (const part of parts) {
        const [name = '', licenseLine = '', ...rest] = part.split('\n');
        if (name.trim() === '' || !licenseLine.startsWith(LICENSE_PREFIX)) {
            return null;
        }
        components.push({
            name: name.trim(),
            license: licenseLine.slice(LICENSE_PREFIX.length).trim(),
            text: rest.join('\n').trim(),
        });
    }
    return components;
}
