import { useEffect, useId, useRef, useState } from 'react';
import { Icon } from './Icon';
import { FOCUS_RING } from './styles';

/** An entry of a Menu. */
export interface MenuItem {
    label: string;
    icon: string;
    onSelect: () => void;
    danger?: boolean;
}

const ENTRY = `flex w-full items-center gap-3 rounded-md px-3 py-2 text-left text-sm hover:bg-subtle ${FOCUS_RING}`;

/**
 * A button that opens a short list of operations below it. The list
 * closes on a choice, on Escape (the focus returns to the button) and on a
 * click outside it.
 */
export function Menu({
    label,
    icon = 'more_vert',
    items,
}: {
    label: string;
    icon?: string;
    items: readonly MenuItem[];
}) {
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

    if (items.length === 0) {
        return null;
    }
    return (
        <div ref={root} className='relative'>
            <button
                ref={button}
                type='button'
                aria-label={label}
                title={label}
                aria-expanded={open}
                aria-controls={panelId}
                onClick={() => setOpen(o => !o)}
                className={`rounded-md p-1.5 text-muted hover:bg-subtle hover:text-ink ${FOCUS_RING}`}
            >
                <Icon name={icon} className='text-xl' />
            </button>
            {open && (
                <ul
                    id={panelId}
                    aria-label={label}
                    className='absolute right-0 z-30 mt-1 w-60 max-w-[calc(100vw-2rem)] rounded-lg border border-line bg-surface p-1 shadow-lg'
                >
                    {items.map(item => (
                        <li key={item.label}>
                            <button
                                type='button'
                                className={`${ENTRY} ${item.danger ? 'text-danger' : 'text-ink'}`}
                                onClick={() => {
                                    setOpen(false);
                                    item.onSelect();
                                }}
                            >
                                <Icon name={item.icon} className='text-xl' />
                                {item.label}
                            </button>
                        </li>
                    ))}
                </ul>
            )}
        </div>
    );
}
