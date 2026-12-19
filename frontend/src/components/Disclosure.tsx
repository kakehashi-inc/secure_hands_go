import type { ReactNode } from 'react';
import { Icon } from './Icon';
import { CONTROL_HEIGHT, FOCUS_RING } from './styles';

/**
 * A part of a form or a page that is folded until it is needed, such as
 * settings that are rarely changed. note tells the values in it while it
 * is folded.
 */
export function Disclosure({
    title,
    note,
    defaultOpen = false,
    onToggle,
    children,
}: {
    title: ReactNode;
    note?: ReactNode;
    defaultOpen?: boolean;
    /** Called with the new state when the part is folded or unfolded. */
    onToggle?: (open: boolean) => void;
    children: ReactNode;
}) {
    return (
        <details
            className='group'
            open={defaultOpen || undefined}
            onToggle={onToggle && (e => onToggle(e.currentTarget.open))}
        >
            <summary
                className={
                    `flex ${CONTROL_HEIGHT} w-fit max-w-full cursor-pointer list-none items-start gap-x-2 rounded-md ` +
                    `pr-2 text-base font-medium text-accent hover:text-accent-hover [&::-webkit-details-marker]:hidden ${FOCUS_RING}`
                }
            >
                <Icon name='expand_more' className='mt-2 text-xl transition-transform group-open:rotate-180' />
                <span className='flex min-w-0 flex-wrap gap-x-2 py-2'>
                    <span>{title}</span>
                    {note !== undefined && <span className='font-normal text-muted group-open:hidden'>{note}</span>}
                </span>
            </summary>
            <div className='space-y-4 pt-3'>{children}</div>
        </details>
    );
}
