import type { ReactNode } from 'react';
import { Icon } from './Icon';

/** The empty state of a list: an icon, one sentence and the main action. */
export function EmptyState({ icon, children, action }: { icon: string; children: ReactNode; action?: ReactNode }) {
    return (
        <div className='flex flex-col items-center gap-3 rounded-lg border border-dashed border-line-strong px-6 py-10 text-center'>
            <Icon name={icon} className='text-4xl text-muted' />
            <p className='text-sm text-muted'>{children}</p>
            {action}
        </div>
    );
}
