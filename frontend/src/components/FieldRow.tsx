import { useId, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';

const LABEL =
    'flex flex-wrap items-center gap-x-2 text-base font-medium text-ink sm:min-h-11 sm:w-36 sm:shrink-0 sm:in-data-rows:w-44 lg:min-h-10';

/**
 * A row of a form: the label on the left and the control on the right, and
 * below the sm width the label above the control. With htmlFor the label
 * names that control; without it the row is a group (role) with the label
 * as its name.
 */
export function FieldRow({
    label,
    htmlFor,
    role = 'group',
    optional = false,
    children,
}: {
    label: ReactNode;
    htmlFor?: string;
    role?: 'group' | 'radiogroup';
    /** Says beside the label that the value may be left out. */
    optional?: boolean;
    children: ReactNode;
}) {
    const id = useId();
    const { t } = useTranslation();
    const single = htmlFor !== undefined;
    const mark = optional && <span className='text-sm font-normal text-muted'>{t('common.optional')}</span>;
    return (
        <div
            role={single ? undefined : role}
            aria-labelledby={single ? undefined : id}
            className='gap-x-4 max-sm:space-y-1 sm:flex sm:items-start'
        >
            {single ? (
                <label htmlFor={htmlFor} className={LABEL}>
                    {label}
                    {mark}
                </label>
            ) : (
                <span id={id} className={LABEL}>
                    {label}
                    {mark}
                </span>
            )}
            <div className='min-w-0 flex-1'>{children}</div>
        </div>
    );
}
