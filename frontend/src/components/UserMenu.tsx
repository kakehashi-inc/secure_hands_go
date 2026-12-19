import { useEffect, useId, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import { logout, useMe } from '../session/session';
import { Icon } from './Icon';
import { CONTROL_HEIGHT, FOCUS_RING, MENU_ENTRY, POPUP } from './styles';

/**
 * The button with the name of the user that opens the user menu: the
 * personal settings and logout.
 */
export function UserMenu() {
    const { t } = useTranslation();
    const me = useMe();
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

    return (
        <div ref={root} className='relative min-w-0'>
            <button
                ref={button}
                type='button'
                aria-expanded={open}
                aria-controls={panelId}
                onClick={() => setOpen(o => !o)}
                className={
                    `flex w-full max-w-56 ${CONTROL_HEIGHT} items-center gap-1 rounded-full py-1.5 pr-2 pl-4 text-base ` +
                    `font-medium text-ink transition-colors hover:bg-subtle max-sm:max-w-32 max-sm:pl-2 ${FOCUS_RING}`
                }
            >
                <span className='truncate py-1'>{me.display_name}</span>
                <Icon name={open ? 'expand_less' : 'expand_more'} className='text-xl text-muted' />
            </button>
            {open && (
                <ul id={panelId} className={`absolute right-0 z-40 mt-2 w-56 max-w-[calc(100vw-2rem)] p-1.5 ${POPUP}`}>
                    <li>
                        <Link to='/account' className={MENU_ENTRY} onClick={() => setOpen(false)}>
                            {t('userMenu.settings')}
                        </Link>
                    </li>
                    <li>
                        <button type='button' className={MENU_ENTRY} onClick={() => void logout()}>
                            {t('userMenu.logout')}
                        </button>
                    </li>
                </ul>
            )}
        </div>
    );
}
