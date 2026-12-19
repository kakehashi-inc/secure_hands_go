import type { ReactNode } from 'react';
import { Icon } from './Icon';
import { CARD } from './styles';

/**
 * A page with a single thing to see or do, in its middle: an icon unless
 * the heading says enough, the heading, a line under it and what to do.
 */
export function FocusCard({
    icon,
    title,
    titleTestId,
    subtitle,
    children,
}: {
    icon?: string;
    title: ReactNode;
    titleTestId?: string;
    subtitle?: ReactNode;
    children?: ReactNode;
}) {
    return (
        <section className={`flex flex-col items-center gap-7 px-5 py-10 text-center sm:px-12 sm:py-14 ${CARD}`}>
            <div className='flex max-w-full flex-col items-center gap-2'>
                {icon !== undefined && <Icon name={icon} className='mb-2 text-6xl text-muted' />}
                <h1
                    className='max-w-full text-2xl font-semibold tracking-tight text-balance wrap-anywhere sm:text-3xl'
                    dir='auto'
                    data-testid={titleTestId}
                >
                    {title}
                </h1>
                {subtitle !== undefined && <p className='text-lg text-balance text-muted'>{subtitle}</p>}
            </div>
            {children}
        </section>
    );
}
