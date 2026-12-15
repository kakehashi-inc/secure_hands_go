import { Outlet } from 'react-router';
import { MachineTranslationNotice } from './MachineTranslationNotice';
import { SiteHeader } from './SiteHeader';

/** The frame of the pages after login. */
export function AppShell() {
    return (
        <div className='flex min-h-screen flex-col'>
            <SiteHeader home='/files' />
            <main className='mx-auto flex w-full max-w-5xl flex-1 flex-col px-4 py-8'>
                <Outlet />
            </main>
            <footer>
                <MachineTranslationNotice />
            </footer>
        </div>
    );
}
