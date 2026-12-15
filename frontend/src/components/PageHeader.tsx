import type { ReactNode } from 'react';

/** The heading of a page with its description and actions. */
export function PageHeader({
    title,
    description,
    actions,
}: {
    title: ReactNode;
    description?: ReactNode;
    actions?: ReactNode;
}) {
    return (
        <div className='mb-6 flex flex-wrap items-start justify-between gap-4'>
            <div className='min-w-0'>
                <h1 className='text-2xl font-semibold tracking-tight break-words'>{title}</h1>
                {description !== undefined && <p className='mt-1 text-sm text-muted'>{description}</p>}
            </div>
            {actions !== undefined && <div className='flex flex-wrap gap-2'>{actions}</div>}
        </div>
    );
}

/** A titled part of a page. */
export function Section({
    title,
    description,
    actions,
    children,
    danger = false,
}: {
    title: ReactNode;
    description?: ReactNode;
    actions?: ReactNode;
    children: ReactNode;
    danger?: boolean;
}) {
    return (
        <section className={`rounded-lg border bg-surface ${danger ? 'border-danger/50' : 'border-line'}`}>
            <div className='flex flex-wrap items-start justify-between gap-3 border-b border-line px-5 py-4'>
                <div className='min-w-0'>
                    <h2 className='text-base font-semibold'>{title}</h2>
                    {description !== undefined && <p className='mt-1 text-sm text-muted'>{description}</p>}
                </div>
                {actions !== undefined && <div className='flex flex-wrap gap-2'>{actions}</div>}
            </div>
            <div className='space-y-4 px-5 py-4'>{children}</div>
        </section>
    );
}
