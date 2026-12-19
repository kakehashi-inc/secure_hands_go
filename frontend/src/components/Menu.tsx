import { useEffect, useId, useRef, useState } from 'react';
import { buttonClass } from './Button';
import { Icon } from './Icon';
import { ICON_BUTTON, MENU_ENTRY, POPUP } from './styles';

/** An entry of a Menu. */
export interface MenuItem {
    label: string;
    icon: string;
    onSelect: () => void;
    danger?: boolean;
}

/**
 * A button that opens a short list of operations below it. The list
 * closes on a choice and on Escape (the focus returns to the button), and
 * on a click outside it.
 */
export function Menu({
    label,
    showLabel = false,
    disabled = false,
    items,
}: {
    label: string;
    /** Shows the label on the button, which is an icon otherwise. */
    showLabel?: boolean;
    disabled?: boolean;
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
                aria-label={showLabel ? undefined : label}
                title={showLabel ? undefined : label}
                aria-expanded={open}
                aria-controls={panelId}
                disabled={disabled}
                onClick={() => setOpen(o => !o)}
                className={showLabel ? buttonClass() : ICON_BUTTON}
            >
                {showLabel && label}
                <Icon name={showLabel ? 'expand_more' : 'more_vert'} className={showLabel ? 'text-xl' : 'text-2xl'} />
            </button>
            {open && (
                <ul
                    id={panelId}
                    aria-label={label}
                    className={`absolute right-0 z-30 mt-1 w-64 max-w-[calc(100vw-2rem)] p-1.5 ${POPUP}`}
                >
                    {items.map(item => (
                        <li key={item.label}>
                            <button
                                type='button'
                                className={`${MENU_ENTRY} ${item.danger ? 'text-danger' : 'text-ink'}`}
                                onClick={() => {
                                    setOpen(false);
                                    button.current?.focus();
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
