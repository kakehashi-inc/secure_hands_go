import { Outlet } from 'react-router';
import { MachineTranslationNotice } from './MachineTranslationNotice';
import { SiteHeader } from './SiteHeader';

/** The frame of the pages that need no login: the login page and the public pages. */
export function PublicShell() {
    return (
        <div className='flex min-h-screen flex-col'>
            <SiteHeader />
            <main className='mx-auto flex w-full max-w-xl flex-1 flex-col px-4 py-10'>
                <Outlet />
            </main>
            <footer>
                <MachineTranslationNotice />
            </footer>
        </div>
    );
}
