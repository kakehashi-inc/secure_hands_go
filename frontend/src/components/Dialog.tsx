import { useEffect, useId, useRef, type FormEvent, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { Icon } from './Icon';
import { FOCUS_RING } from './styles';

export interface DialogProps {
    open: boolean;
    title: ReactNode;
    /** Called on the close button and on Escape. */
    onClose: () => void;
    /** Makes the body a form that calls onSubmit. */
    onSubmit?: (e: FormEvent<HTMLFormElement>) => void;
    /** The buttons at the bottom. */
    footer?: ReactNode;
    children: ReactNode;
    /** A wider dialog. */
    wide?: boolean;
}

/**
 * A modal dialog (the native <dialog>, which keeps the focus inside and
 * closes on Escape). Below the sm width it fills the screen.
 */
export function Dialog({ open, title, onClose, onSubmit, footer, children, wide = false }: DialogProps) {
    const { t } = useTranslation();
    const ref = useRef<HTMLDialogElement>(null);
    const titleId = useId();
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
    if (!open) {
        return null;
    }
    const body = (
        <>
            <div className='flex items-start justify-between gap-4 border-b border-line px-5 py-4'>
                <h2 id={titleId} className='text-lg font-semibold'>
                    {title}
                </h2>
                <button
                    type='button'
                    onClick={onClose}
                    className={`-m-1 rounded p-1 text-muted hover:bg-subtle hover:text-ink ${FOCUS_RING}`}
                    aria-label={t('common.close')}
                >
                    <Icon name='close' className='text-xl' />
                </button>
            </div>
            <div className='min-h-0 flex-1 space-y-4 overflow-y-auto px-5 py-4'>{children}</div>
            {footer !== undefined && (
                <div className='flex flex-wrap justify-end gap-2 border-t border-line px-5 py-3'>{footer}</div>
            )}
        </>
    );
    return (
        <dialog
            ref={ref}
            aria-labelledby={titleId}
            onCancel={e => {
                e.preventDefault();
                onClose();
            }}
            className={
                'm-auto flex max-h-[calc(100dvh-2rem)] w-[calc(100%-2rem)] flex-col rounded-lg border border-line bg-surface p-0 text-ink shadow-xl ' +
                'backdrop:bg-overlay max-sm:h-dvh max-sm:max-h-none max-sm:w-full max-sm:max-w-none max-sm:rounded-none ' +
                (wide ? 'max-w-2xl' : 'max-w-lg')
            }
        >
            {onSubmit !== undefined ? (
                <form noValidate onSubmit={onSubmit} className='flex min-h-0 flex-1 flex-col'>
                    {body}
                </form>
            ) : (
                body
            )}
        </dialog>
    );
}
