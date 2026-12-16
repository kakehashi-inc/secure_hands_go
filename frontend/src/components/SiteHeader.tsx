import type { ReactNode } from 'react';
import { PAGE_BRANDING } from '../site';
import { SiteLogo } from './SiteLogo';

/**
 * The bar at the top of the pages without the menu: the logo or the name of
 * the site, and actions to the right.
 */
export function SiteHeader({ actions }: { actions?: ReactNode }) {
    return (
        <header className='border-b border-line bg-surface'>
            <div className='mx-auto flex max-w-5xl items-center justify-between gap-4 px-4 py-3'>
                <span className='min-w-0 truncate text-base font-semibold'>
                    <SiteLogo name={PAGE_BRANDING.siteName} logoUrl={PAGE_BRANDING.logoUrl} size='header' />
                </span>
                {actions}
            </div>
        </header>
    );
}
