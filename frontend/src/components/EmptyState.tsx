import type { ReactNode } from 'react';

/** The empty state of a list: one sentence and the main action. */
export function EmptyState({ children, action }: { children: ReactNode; action?: ReactNode }) {
    return (
        <div className='flex flex-col items-center gap-3 px-6 py-12 text-center'>
            <p className='text-base text-muted'>{children}</p>
            {action}
        </div>
    );
}
