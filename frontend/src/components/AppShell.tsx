import { useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Link, Outlet, useLocation, useNavigate } from 'react-router';
import { useSystemConfig } from '../api/system';
import { recoveryCodesLow } from '../lib/twoFactor';
import { useMe } from '../session/session';
import { PAGE_BRANDING } from '../site';
import { setQueuePanelOpen, useUploadQueue } from '../uploads/uploadQueue';
import { buttonClass } from './Button';
import { Icon } from './Icon';
import { InlineAlert } from './InlineAlert';
import { MachineTranslationNotice } from './MachineTranslationNotice';
import { NavMenu } from './NavMenu';
import { SiteLogo } from './SiteLogo';
import { CONTROL_HEIGHT, FOCUS_RING, ICON_BUTTON, TEXT_LINK } from './styles';
import { UploadQueuePanel } from './UploadQueuePanel';
import { UserMenu } from './UserMenu';

/** The state of a move to /files that brings the upload panel into view. */
export interface OpenUploadState {
    openUpload: number;
}

/**
 * The upload button of the top bar, which moves to the upload panel of the
 * files page, and the progress of the upload queue while it has rows.
 */
function UploadButton() {
    const { t } = useTranslation();
    const navigate = useNavigate();
    const view = useUploadQueue();
    return (
        <div className='flex items-center gap-1'>
            {view.active && (
                <button
                    type='button'
                    onClick={() => setQueuePanelOpen(true)}
                    className={`flex ${CONTROL_HEIGHT} items-center gap-1 rounded-full px-3 text-sm text-muted hover:bg-subtle hover:text-ink ${FOCUS_RING}`}
                    aria-label={t('upload.showQueue', { done: view.done, total: view.total })}
                >
                    <Icon
                        name='cloud_upload'
                        className='animate-pulse text-xl text-accent motion-reduce:animate-none'
                    />
                    <span aria-hidden='true'>
                        {view.done}/{view.total}
                    </span>
                </button>
            )}
            <button
                type='button'
                className={`${buttonClass('secondary')} max-sm:px-3`}
                onClick={() => void navigate('/files', { state: { openUpload: Date.now() } satisfies OpenUploadState })}
            >
                <Icon name='upload' className='text-xl' />
                <span className='max-sm:sr-only'>{t('upload.button')}</span>
            </button>
        </div>
    );
}

/** The page of the account with two-factor authentication. */
const ACCOUNT_PATH = '/account';

/**
 * The warning above every page but the settings page of the account while
 * the user has two or fewer unused recovery codes, with a link to new ones.
 */
function RecoveryCodesNotice() {
    const { t } = useTranslation();
    const me = useMe();
    const { pathname } = useLocation();
    if (!recoveryCodesLow(me) || pathname === ACCOUNT_PATH) {
        return null;
    }
    return (
        <InlineAlert tone='warning' className='mb-6'>
            {t('twoFactor.recoveryLow')}{' '}
            <Link to={ACCOUNT_PATH} className={TEXT_LINK}>
                {t('twoFactor.recoveryLowLink')}
            </Link>
        </InlineAlert>
    );
}

/**
 * The link to the files with the logo or the name of the site, as the site
 * values say (the values of the page until they are read).
 */
function SiteLink({ onNavigate }: { onNavigate?: () => void }) {
    const { data: config } = useSystemConfig();
    return (
        <Link
            to='/files'
            onClick={onNavigate}
            className={`block truncate rounded text-lg font-semibold tracking-tight text-ink ${FOCUS_RING}`}
        >
            <SiteLogo
                name={config?.site_name ?? PAGE_BRANDING.siteName}
                logoUrl={config === undefined ? PAGE_BRANDING.logoUrl : config.logo_url}
                size='bar'
            />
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
            className='m-0 h-dvh max-h-none w-72 max-w-[85vw] border-r border-line bg-raised p-0 text-ink backdrop:bg-overlay'
        >
            {open && (
                <div className='flex h-full flex-col'>
                    <div className='flex items-center justify-between gap-2 py-3 pr-2 pl-6'>
                        <SiteLink onNavigate={onClose} />
                        <button type='button' onClick={onClose} aria-label={t('nav.close')} className={ICON_BUTTON}>
                            <Icon name='close' className='text-2xl' />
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
 * warning of few recovery codes, the page and the machine translation note.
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
            <div className='hidden border-r border-line bg-surface lg:sticky lg:top-0 lg:flex lg:h-screen lg:w-64 lg:shrink-0 lg:flex-col'>
                <div className='px-6 py-4'>
                    <SiteLink />
                </div>
                <NavMenu />
            </div>
            <div className='flex min-w-0 flex-1 flex-col'>
                <header className='sticky top-0 z-30 border-b border-line bg-surface'>
                    <div className='flex min-h-15 items-center gap-2 px-3 py-2 sm:px-6 lg:px-8'>
                        <button
                            type='button'
                            onClick={() => setDrawer(true)}
                            aria-label={t('nav.open')}
                            aria-expanded={drawer}
                            className={`${ICON_BUTTON} lg:hidden`}
                        >
                            <Icon name='menu' className='text-2xl' />
                        </button>
                        <div className='min-w-0 lg:hidden'>
                            <SiteLink />
                        </div>
                        <div className='ml-auto flex min-w-0 items-center gap-2'>
                            <UploadButton />
                            <UserMenu />
                        </div>
                    </div>
                </header>
                <main className='mx-auto flex w-full max-w-6xl flex-1 flex-col px-4 py-6 sm:px-6 lg:px-8 lg:py-8'>
                    <RecoveryCodesNotice />
                    <Outlet />
                </main>
                <footer>
                    <MachineTranslationNotice />
                </footer>
            </div>
            <MenuDrawer open={drawer} onClose={() => setDrawer(false)} />
            <UploadQueuePanel />
        </div>
    );
}
