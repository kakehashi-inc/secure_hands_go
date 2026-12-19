import type { ReactNode } from 'react';
import { Outlet } from 'react-router';
import { PublicFooter } from './PublicFooter';
import { SiteHeader } from './SiteHeader';

/**
 * The frame of the pages without the menu: the login page, the public
 * pages and the password change that a user must make first. It shows
 * children, or the matched route without them; actions go to the right of
 * the header.
 */
export function PublicShell({ children, actions }: { children?: ReactNode; actions?: ReactNode }) {
    return (
        <div className='flex min-h-screen flex-col'>
            <SiteHeader actions={actions} />
            <main className='mx-auto flex w-full max-w-2xl flex-1 flex-col px-4 py-8 sm:py-14'>
                {children ?? <Outlet />}
            </main>
            <PublicFooter />
        </div>
    );
}
