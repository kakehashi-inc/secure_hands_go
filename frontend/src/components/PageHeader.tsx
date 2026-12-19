import type { ReactNode } from 'react';
import { CARD } from './styles';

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
        <div className='mb-5 flex flex-wrap items-center justify-between gap-x-6 gap-y-3'>
            <div className={`min-w-0 flex-1 sm:basis-48 ${description === undefined ? 'basis-auto' : 'basis-48'}`}>
                <h1 className='text-3xl font-semibold tracking-tight wrap-anywhere'>{title}</h1>
                {description !== undefined && <p className='mt-1 text-base wrap-anywhere text-muted'>{description}</p>}
            </div>
            {actions !== undefined && <div className='flex max-w-full flex-wrap items-center gap-2'>{actions}</div>}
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
    children?: ReactNode;
    danger?: boolean;
}) {
    return (
        <section className={`space-y-4 p-5 sm:p-6 ${danger ? 'rounded-lg border border-danger/50 bg-surface' : CARD}`}>
            <div className='flex flex-wrap items-start justify-between gap-3'>
                <div className='min-w-0 flex-1 basis-64'>
                    <h2 className='text-xl font-semibold tracking-tight'>{title}</h2>
                    {description !== undefined && <p className='mt-1 text-sm text-muted'>{description}</p>}
                </div>
                {actions !== undefined && <div className='flex max-w-full flex-wrap gap-2'>{actions}</div>}
            </div>
            {children}
        </section>
    );
}
