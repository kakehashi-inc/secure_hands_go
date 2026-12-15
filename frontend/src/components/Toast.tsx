import { createContext, useCallback, useContext, useMemo, useRef, useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { Icon } from './Icon';
import { FOCUS_RING } from './styles';

/** How long a success toast stays, in milliseconds. */
export const SUCCESS_TOAST_MS = 4_000;
/** How long a toast that offers to undo a deletion stays, in milliseconds. */
export const UNDO_TOAST_MS = 10_000;
/** How many toasts are shown at once. */
export const MAX_TOASTS = 3;

/** A button in a toast, such as "Undo". */
export interface ToastAction {
    label: string;
    onClick: () => void;
}

interface ToastItem {
    id: number;
    tone: 'success' | 'error';
    text: string;
    action?: ToastAction;
}

interface ToastApi {
    /** Shows a success message for 4 seconds, or for 10 seconds with an action. */
    success(text: string, action?: ToastAction): void;
    /** Shows an error message until it is closed. */
    error(text: string): void;
}

const ToastContext = createContext<ToastApi | null>(null);
const DockContext = createContext<HTMLElement | null>(null);

/** Returns the toasts of the page. */
export function useToast(): ToastApi {
    const api = useContext(ToastContext);
    if (api === null) {
        throw new Error('useToast outside ToastProvider');
    }
    return api;
}

/**
 * Returns the place under the toasts where a panel that stays at the bottom
 * of the screen (the upload queue) is drawn, or null before it exists.
 */
export function useToastDock(): HTMLElement | null {
    return useContext(DockContext);
}

/**
 * Holds the toasts of the page: at most three, at the bottom right from the
 * lg width and at the bottom center below it, above the dock of panels.
 * Successes are announced as status and errors as alerts.
 */
export function ToastProvider({ children }: { children: ReactNode }) {
    const { t } = useTranslation();
    const [items, setItems] = useState<ToastItem[]>([]);
    const [dock, setDock] = useState<HTMLElement | null>(null);
    const nextId = useRef(1);
    const remove = useCallback((id: number) => setItems(list => list.filter(i => i.id !== id)), []);
    const push = useCallback(
        (tone: ToastItem['tone'], text: string, action?: ToastAction) => {
            const id = nextId.current++;
            setItems(list => [...list, { id, tone, text, action }].slice(-MAX_TOASTS));
            if (tone === 'success') {
                window.setTimeout(() => remove(id), action === undefined ? SUCCESS_TOAST_MS : UNDO_TOAST_MS);
            }
        },
        [remove]
    );
    const api = useMemo<ToastApi>(
        () => ({
            success: (text, action) => push('success', text, action),
            error: text => push('error', text),
        }),
        [push]
    );
    const successes = items.filter(i => i.tone === 'success');
    const errors = items.filter(i => i.tone === 'error');
    const card = (item: ToastItem) => (
        <div
            key={item.id}
            className='pointer-events-auto flex w-full items-start gap-2 rounded-md border border-line bg-surface px-3 py-2 text-sm text-ink shadow-lg'
        >
            <Icon
                name={item.tone === 'success' ? 'check_circle' : 'error'}
                className={`text-lg ${item.tone === 'success' ? 'text-success' : 'text-danger'}`}
            />
            <p className='min-w-0 flex-1 break-words'>{item.text}</p>
            {item.action !== undefined && (
                <button
                    type='button'
                    onClick={() => {
                        remove(item.id);
                        item.action?.onClick();
                    }}
                    className={`-my-0.5 rounded px-2 py-0.5 font-medium text-accent hover:bg-subtle ${FOCUS_RING}`}
                >
                    {item.action.label}
                </button>
            )}
            <button
                type='button'
                onClick={() => remove(item.id)}
                className={`-m-0.5 rounded p-0.5 text-muted hover:bg-subtle hover:text-ink ${FOCUS_RING}`}
                aria-label={t('common.close')}
            >
                <Icon name='close' className='text-base' />
            </button>
        </div>
    );
    return (
        <ToastContext.Provider value={api}>
            <DockContext.Provider value={dock}>{children}</DockContext.Provider>
            <div className='pointer-events-none fixed inset-x-0 bottom-4 z-50 flex flex-col items-center gap-2 px-4 lg:right-4 lg:left-auto lg:w-96 lg:items-end'>
                <div role='alert' className='flex w-full flex-col gap-2'>
                    {errors.map(card)}
                </div>
                <div role='status' className='flex w-full flex-col gap-2'>
                    {successes.map(card)}
                </div>
                <div ref={setDock} className='w-full' />
            </div>
        </ToastContext.Provider>
    );
}
