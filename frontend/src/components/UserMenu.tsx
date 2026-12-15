import { useEffect, useId, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import { api } from '../api/client';
import { setQueryData } from '../api/query';
import type { Me, Theme } from '../api/types';
import { errorMessage } from '../lib/errors';
import { applyTheme, logout, useMe } from '../session/session';
import { PAGE_BRANDING } from '../site';
import { Icon } from './Icon';
import { FOCUS_RING } from './styles';
import { useToast } from './Toast';

const THEMES: { value: Theme; icon: string }[] = [
    { value: 'auto', icon: 'brightness_auto' },
    { value: 'light', icon: 'light_mode' },
    { value: 'dark', icon: 'dark_mode' },
];

const ENTRY = `flex w-full items-center gap-3 rounded-md px-3 py-2 text-left text-sm text-ink hover:bg-subtle ${FOCUS_RING}`;

/**
 * The button with the name of the user that opens the user menu: personal
 * settings, the theme, the privacy policy of the site and logout.
 */
export function UserMenu() {
    const { t } = useTranslation();
    const me = useMe();
    const toast = useToast();
    const [open, setOpen] = useState(false);
    const panelId = useId();
    const root = useRef<HTMLDivElement>(null);
    const button = useRef<HTMLButtonElement>(null);

    useEffect(() => {
        if (!open) {
            return;
        }
        const onPointer = (e: PointerEvent) => {
            if (e.target instanceof Node && !root.current?.contains(e.target)) {
                setOpen(false);
            }
        };
        const onKey = (e: KeyboardEvent) => {
            if (e.key === 'Escape') {
                setOpen(false);
                button.current?.focus();
            }
        };
        document.addEventListener('pointerdown', onPointer);
        document.addEventListener('keydown', onKey);
        return () => {
            document.removeEventListener('pointerdown', onPointer);
            document.removeEventListener('keydown', onKey);
        };
    }, [open]);

    const chooseTheme = async (theme: Theme) => {
        if (theme === me.theme) {
            return;
        }
        applyTheme(theme);
        try {
            setQueryData('me', await api<Me>('/me', { method: 'PATCH', body: { theme } }));
        } catch (e) {
            applyTheme(me.theme);
            toast.error(errorMessage(t, e));
        }
    };

    return (
        <div ref={root} className='relative'>
            <button
                ref={button}
                type='button'
                aria-expanded={open}
                aria-controls={panelId}
                onClick={() => setOpen(o => !o)}
                className={`flex max-w-[14rem] items-center gap-2 rounded-md px-2 py-1.5 text-sm font-medium text-ink hover:bg-subtle ${FOCUS_RING}`}
            >
                <Icon name='account_circle' className='text-2xl text-muted' />
                <span className='truncate'>{me.display_name}</span>
                <Icon name={open ? 'expand_less' : 'expand_more'} className='text-lg text-muted' />
            </button>
            {open && (
                <div
                    id={panelId}
                    className='absolute right-0 z-40 mt-2 w-72 max-w-[calc(100vw-2rem)] rounded-lg border border-line bg-surface p-2 shadow-lg'
                >
                    <div className='border-b border-line px-3 pt-1 pb-3'>
                        <p className='truncate text-sm font-semibold'>{me.display_name}</p>
                        <p className='truncate text-xs text-muted'>{me.email}</p>
                    </div>
                    <ul className='py-2'>
                        <li>
                            <Link to='/account/preferences' className={ENTRY} onClick={() => setOpen(false)}>
                                <Icon name='settings' className='text-xl text-muted' />
                                {t('userMenu.settings')}
                            </Link>
                        </li>
                        {PAGE_BRANDING.privacyPolicyUrl !== null && (
                            <li>
                                <a href={PAGE_BRANDING.privacyPolicyUrl} className={ENTRY}>
                                    <Icon name='policy' className='text-xl text-muted' />
                                    {t('footer.privacyPolicy')}
                                </a>
                            </li>
                        )}
                    </ul>
                    <div className='border-t border-line px-3 py-3'>
                        <p id={`${panelId}-theme`} className='mb-2 text-xs font-medium text-muted'>
                            {t('settings.theme')}
                        </p>
                        <div role='group' aria-labelledby={`${panelId}-theme`} className='grid grid-cols-3 gap-1'>
                            {THEMES.map(({ value, icon }) => (
                                <button
                                    key={value}
                                    type='button'
                                    aria-pressed={me.theme === value}
                                    onClick={() => void chooseTheme(value)}
                                    className={
                                        `flex flex-col items-center gap-0.5 rounded-md border px-1 py-1.5 text-xs ${FOCUS_RING} ` +
                                        (me.theme === value
                                            ? 'border-accent bg-accent-soft text-ink'
                                            : 'border-line text-muted hover:bg-subtle hover:text-ink')
                                    }
                                >
                                    <Icon name={icon} className='text-lg' />
                                    {t(`settings.themes.${value}`)}
                                </button>
                            ))}
                        </div>
                    </div>
                    <div className='border-t border-line pt-2'>
                        <button type='button' className={ENTRY} onClick={() => void logout()}>
                            <Icon name='logout' className='text-xl text-muted' />
                            {t('userMenu.logout')}
                        </button>
                    </div>
                </div>
            )}
        </div>
    );
}
