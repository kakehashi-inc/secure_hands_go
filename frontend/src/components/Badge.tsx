import type { ReactNode } from 'react';

export type BadgeTone = 'neutral' | 'accent' | 'danger' | 'warning' | 'success' | 'info';

const TONES: Record<BadgeTone, string> = {
    neutral: 'bg-subtle text-ink',
    accent: 'bg-accent-soft text-ink',
    danger: 'bg-danger-soft text-danger',
    warning: 'bg-warning-soft text-warning',
    success: 'bg-success-soft text-success',
    info: 'bg-info-soft text-info',
};

/** A short label such as a state or a permission. It wraps only between words. */
export function Badge({
    tone = 'neutral',
    children,
    title,
}: {
    tone?: BadgeTone;
    children: ReactNode;
    title?: string;
}) {
    return (
        <span
            title={title}
            className={`inline-flex items-center rounded-full border border-transparent px-2 py-px text-sm font-medium break-keep ${TONES[tone]}`}
        >
            {children}
        </span>
    );
}
