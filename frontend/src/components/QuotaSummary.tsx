import { useTranslation } from 'react-i18next';
import type { Quota } from '../api/types';
import { formatBytes } from '../i18n/format';
import { ProgressBar } from './ProgressBar';

const PARTS = ['own_files', 'group_uploads', 'shared_uploads', 'open_uploads'] as const;

/**
 * The storage of the user: "used / limit" (only the use when there is no
 * limit) with a bar, and what the use is made of.
 */
export function QuotaSummary({ quota }: { quota: Quota }) {
    const { t, i18n } = useTranslation();
    const used = formatBytes(quota.used_bytes, i18n.language);
    const limit = quota.limit_bytes;
    return (
        <div className='space-y-2 text-base'>
            <p>
                {limit === null
                    ? t('preferences.storageUnlimited', { used })
                    : t('preferences.storageUsed', { used, limit: formatBytes(limit, i18n.language) })}
            </p>
            {limit !== null && limit > 0 && (
                <ProgressBar
                    className='w-full max-w-sm'
                    max={limit}
                    value={quota.used_bytes}
                    label={t('preferences.storage')}
                />
            )}
            <ul className='flex flex-wrap gap-x-4 gap-y-0.5 text-sm text-muted'>
                {PARTS.map(p => (
                    <li key={p}>{t(`quota.${p}`, { size: formatBytes(quota.breakdown[p], i18n.language) })}</li>
                ))}
            </ul>
        </div>
    );
}
