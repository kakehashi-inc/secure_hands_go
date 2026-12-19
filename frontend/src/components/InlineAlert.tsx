import type { ReactNode } from 'react';
import { Icon } from './Icon';

export type AlertTone = 'info' | 'warning' | 'danger' | 'success';

const TONES: Record<AlertTone, { box: string; icon: string; name: string }> = {
    info: { box: 'border-transparent bg-info-soft', icon: 'text-info', name: 'info' },
    warning: { box: 'border-warning/40 bg-warning-soft', icon: 'text-warning', name: 'warning' },
    danger: { box: 'border-danger/40 bg-danger-soft', icon: 'text-danger', name: 'error' },
    success: { box: 'border-success/40 bg-success-soft', icon: 'text-success', name: 'check_circle' },
};

/**
 * A message box in the flow of the page. live announces it: as an alert for
 * danger, as a status otherwise.
 */
export function InlineAlert({
    tone = 'info',
    live = false,
    children,
    className = '',
}: {
    tone?: AlertTone;
    live?: boolean;
    children: ReactNode;
    className?: string;
}) {
    const style = TONES[tone];
    const role = live ? (tone === 'danger' ? 'alert' : 'status') : undefined;
    return (
        <div
            role={role}
            className={`flex gap-3 rounded-md border px-4 py-3 text-left text-base text-ink ${style.box} ${className}`}
        >
            <Icon name={style.name} className={`text-2xl ${style.icon}`} />
            <div className='min-w-0 flex-1'>{children}</div>
        </div>
    );
}
