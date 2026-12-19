import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';

/** The classes that put the two ends side by side, from the container width that holds both. */
const LAYOUT = {
    date: { row: '@sm:flex @sm:items-start @sm:gap-2 @sm:space-y-0', name: '@sm:hidden', dash: '@sm:block' },
    dateTime: {
        row: '@min-[40rem]:flex @min-[40rem]:items-start @min-[40rem]:gap-2 @min-[40rem]:space-y-0',
        name: '@min-[40rem]:hidden',
        dash: '@min-[40rem]:block',
    },
} as const;

/**
 * The start and the end of a range: side by side with a dash between them,
 * and in a narrow place one above the other with their names. Each input
 * has a name of its own for assistive technology.
 */
export function RangeFields({ kind, from, to }: { kind: keyof typeof LAYOUT; from: ReactNode; to: ReactNode }) {
    const { t } = useTranslation();
    const layout = LAYOUT[kind];
    return (
        <div className='@container'>
            <div className={`space-y-2 ${layout.row}`}>
                <div>
                    <span aria-hidden='true' className={`block text-sm text-muted ${layout.name}`}>
                        {t('dateInput.from')}
                    </span>
                    {from}
                </div>
                <span aria-hidden='true' className={`hidden pt-2 ${layout.dash}`}>
                    –
                </span>
                <div>
                    <span aria-hidden='true' className={`block text-sm text-muted ${layout.name}`}>
                        {t('dateInput.to')}
                    </span>
                    {to}
                </div>
            </div>
        </div>
    );
}
