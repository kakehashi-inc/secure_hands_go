import type { ReactNode } from 'react';
import { SITE_NAME } from '../site';

/** The bar at the top of the pages without the menu: the site name and actions to the right. */
export function SiteHeader({ actions }: { actions?: ReactNode }) {
    return (
        <header className='border-b border-line bg-surface'>
            <div className='mx-auto flex max-w-5xl items-center justify-between gap-4 px-4 py-3'>
                <span className='min-w-0 truncate text-base font-semibold'>{SITE_NAME}</span>
                {actions}
            </div>
        </header>
    );
}
