import { useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Link, Outlet, useLocation } from 'react-router';
import { SITE_NAME } from '../site';
import { Icon } from './Icon';
import { MachineTranslationNotice } from './MachineTranslationNotice';
import { NavMenu } from './NavMenu';
import { FOCUS_RING } from './styles';
import { UserMenu } from './UserMenu';

function SiteLink({ onNavigate }: { onNavigate?: () => void }) {
    return (
        <Link
            to='/files'
            onClick={onNavigate}
            className={`truncate rounded text-base font-semibold text-ink ${FOCUS_RING}`}
        >
            {SITE_NAME}
        </Link>
    );
}

/** The menu below the lg width: a sheet from the left over the page. */
function MenuDrawer({ open, onClose }: { open: boolean; onClose: () => void }) {
    const { t } = useTranslation();
    const ref = useRef<HTMLDialogElement>(null);
    useEffect(() => {
        const el = ref.current;
        if (el === null) {
            return;
        }
        if (open && !el.open) {
            el.showModal();
        } else if (!open && el.open) {
            el.close();
        }
    }, [open]);
    return (
        <dialog
            ref={ref}
            aria-label={t('nav.label')}
            onCancel={e => {
                e.preventDefault();
                onClose();
            }}
            onClick={e => {
                if (e.target === e.currentTarget) {
                    onClose();
                }
            }}
            className='m-0 h-dvh max-h-none w-72 max-w-[85vw] border-r border-line bg-surface p-0 text-ink backdrop:bg-overlay'
        >
            {open && (
                <div className='flex h-full flex-col'>
                    <div className='flex items-center justify-between gap-2 border-b border-line px-4 py-3'>
                        <SiteLink onNavigate={onClose} />
                        <button
                            type='button'
                            onClick={onClose}
                            aria-label={t('nav.close')}
                            className={`rounded p-1 text-muted hover:bg-subtle hover:text-ink ${FOCUS_RING}`}
                        >
                            <Icon name='close' className='text-xl' />
                        </button>
                    </div>
                    <NavMenu onNavigate={onClose} />
                </div>
            )}
        </dialog>
    );
}

/**
 * The frame of the pages after login: the menu at the left from the lg
 * width (a drawer below it), the bar with the user menu at the top, the
 * page and the machine translation note.
 */
export function AppShell() {
    const { t } = useTranslation();
    const [drawer, setDrawer] = useState(false);
    const { pathname } = useLocation();
    const [shownPath, setShownPath] = useState(pathname);
    if (shownPath !== pathname) {
        // A new page closes the drawer.
        setShownPath(pathname);
        setDrawer(false);
    }
    return (
        <div className='min-h-screen lg:flex'>
            <div className='hidden border-r border-line bg-surface lg:sticky lg:top-0 lg:flex lg:h-screen lg:w-60 lg:shrink-0 lg:flex-col'>
                <div className='border-b border-line px-6 py-3.5'>
                    <SiteLink />
                </div>
                <NavMenu />
            </div>
            <div className='flex min-w-0 flex-1 flex-col'>
                <header className='sticky top-0 z-30 border-b border-line bg-surface'>
                    <div className='flex items-center gap-2 px-4 py-2 sm:px-6'>
                        <button
                            type='button'
                            onClick={() => setDrawer(true)}
                            aria-label={t('nav.open')}
                            aria-expanded={drawer}
                            className={`-ml-1 rounded p-1.5 text-ink hover:bg-subtle lg:hidden ${FOCUS_RING}`}
                        >
                            <Icon name='menu' className='text-2xl' />
                        </button>
                        <div className='min-w-0 lg:hidden'>
                            <SiteLink />
                        </div>
                        <div className='ml-auto'>
                            <UserMenu />
                        </div>
                    </div>
                </header>
                <main className='mx-auto flex w-full max-w-6xl flex-1 flex-col px-4 py-6 sm:px-6 lg:px-8'>
                    <Outlet />
                </main>
                <footer>
                    <MachineTranslationNotice />
                </footer>
            </div>
            <MenuDrawer open={drawer} onClose={() => setDrawer(false)} />
        </div>
    );
}
