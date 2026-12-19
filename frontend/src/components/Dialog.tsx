import { useEffect, useId, useRef, type FormEvent, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { useInvalidFocus } from '../hooks/useInvalidFocus';
import { Icon } from './Icon';
import { ICON_BUTTON } from './styles';

const WIDTHS = { md: 'max-w-xl', lg: 'max-w-4xl', xl: 'max-w-5xl' } as const;

export interface DialogProps {
    open: boolean;
    title: ReactNode;
    /** Called on the close button and on Escape. */
    onClose: () => void;
    /** Makes the body a form that calls onSubmit and then moves the focus to the first wrong input, if any. */
    onSubmit?: (e: FormEvent<HTMLFormElement>) => void;
    /** The buttons at the bottom. */
    footer?: ReactNode;
    children: ReactNode;
    /** The greatest width: a short form, a form of several columns, or a page of them. */
    size?: keyof typeof WIDTHS;
}

/**
 * A modal dialog (the native <dialog>, which keeps the focus inside and
 * closes on Escape). It opens with the focus on the element that has the
 * data-autofocus attribute, or on the close button, and gives the focus
 * back when it closes. Below the sm width it fills the screen.
 */
export function Dialog({ open, title, onClose, onSubmit, footer, children, size = 'md' }: DialogProps) {
    const { t } = useTranslation();
    const ref = useRef<HTMLDialogElement>(null);
    const titleId = useId();
    const seekInvalid = useInvalidFocus(ref);
    useEffect(() => {
        const el = ref.current;
        if (el === null) {
            return;
        }
        const opener = document.activeElement;
        el.showModal();
        el.querySelector<HTMLElement>('[data-autofocus]')?.focus();
        return () => {
            if (opener instanceof HTMLElement) {
                opener.focus({ preventScroll: true });
            }
        };
    }, [open]);
    if (!open) {
        return null;
    }
    const body = (
        <>
            <div className='flex items-start justify-between gap-4 px-5 pt-5 pb-3 sm:px-6'>
                <h2 id={titleId} className='min-w-0 text-xl font-semibold tracking-tight wrap-anywhere'>
                    {title}
                </h2>
                <button
                    type='button'
                    onClick={onClose}
                    className={`-mt-1.5 -mr-2 ${ICON_BUTTON}`}
                    aria-label={t('common.close')}
                >
                    <Icon name='close' className='text-2xl' />
                </button>
            </div>
            <div className='min-h-0 flex-1 space-y-4 overflow-y-auto px-5 pt-1 pb-5 sm:px-6'>{children}</div>
            {footer !== undefined && (
                <div className='flex flex-wrap justify-end gap-2 border-t border-line px-5 py-4 sm:px-6'>{footer}</div>
            )}
        </>
    );
    return (
        <dialog
            ref={ref}
            aria-labelledby={titleId}
            onCancel={e => {
                // The cancel event of a dialog or of a file input inside reaches this one too.
                if (e.target === e.currentTarget) {
                    e.preventDefault();
                    onClose();
                }
            }}
            className={
                'm-auto flex max-h-[calc(100dvh-2rem)] w-[calc(100%-2rem)] flex-col rounded-xl border border-transparent bg-raised p-0 text-ink shadow-panel ' +
                'animate-appear motion-reduce:animate-none ' +
                'backdrop:bg-overlay max-sm:h-dvh max-sm:max-h-none max-sm:w-full max-sm:max-w-none max-sm:rounded-none ' +
                WIDTHS[size]
            }
        >
            {onSubmit !== undefined ? (
                <form
                    noValidate
                    onSubmit={e => {
                        onSubmit(e);
                        seekInvalid();
                    }}
                    className='flex min-h-0 flex-1 flex-col'
                >
                    {body}
                </form>
            ) : (
                body
            )}
        </dialog>
    );
}
