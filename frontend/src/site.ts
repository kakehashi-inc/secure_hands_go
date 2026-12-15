import { readMeta } from './meta';

/**
 * The site name from <meta name="sh-site-name">, or the title of the page
 * when the meta is absent (the development server). It is read once, before
 * any page changes the title.
 */
export const SITE_NAME: string = readMeta('sh-site-name') ?? (typeof document === 'undefined' ? '' : document.title);

/** A link of the footer of the public pages. */
export interface FooterLink {
    label: string;
    url: string;
}

/** The branding values that the server put in the page for the pages before login. */
export interface PageBranding {
    siteName: string;
    privacyPolicyUrl: string | null;
    footerLinks: FooterLink[];
    loginNotice: string | null;
    logoUrl: string | null;
}

/** Parses the JSON of <meta name="sh-footer-links">; anything else than a list of links is no links. */
export function parseFooterLinks(json: string | null): FooterLink[] {
    if (json === null) {
        return [];
    }
    try {
        const value: unknown = JSON.parse(json);
        if (!Array.isArray(value)) {
            return [];
        }
        return value.filter(
            (l): l is FooterLink =>
                typeof l === 'object' && l !== null && typeof l.label === 'string' && typeof l.url === 'string'
        );
    } catch {
        return [];
    }
}

/** The branding values of the page, read once. */
export const PAGE_BRANDING: PageBranding = {
    siteName: SITE_NAME,
    privacyPolicyUrl: readMeta('sh-privacy-url'),
    footerLinks: parseFooterLinks(readMeta('sh-footer-links')),
    loginNotice: readMeta('sh-login-notice'),
    logoUrl: readMeta('sh-logo'),
};

/**
 * Whether the server found a session past its second factor in the request
 * of the page (<meta name="sh-signed-in">), or null on a page that the
 * server did not prepare (the development server), where only the API can
 * tell.
 */
export const SIGNED_IN: boolean | null = readMeta('sh-base-path') === null ? null : readMeta('sh-signed-in') === 'true';
