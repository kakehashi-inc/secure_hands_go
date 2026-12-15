import { readMeta } from './meta';

/**
 * The site name from <meta name="sh-site-name">, or the title of the page
 * when the meta is absent (the development server). It is read once, before
 * any page changes the title.
 */
export const SITE_NAME: string = readMeta('sh-site-name') ?? document.title;
