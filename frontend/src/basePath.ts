import { readMeta } from './meta';

/**
 * The path that the site lives under, without the trailing "/" ("" at the
 * root), from <meta name="sh-base-path">. It is read once; the server sets it
 * from the public URL, and the development server leaves it out.
 */
export const BASE_PATH: string = readMeta('sh-base-path') ?? '';

/** Returns path (which starts with "/") under the base path. */
export function sitePath(path: string): string {
    return BASE_PATH + path;
}
