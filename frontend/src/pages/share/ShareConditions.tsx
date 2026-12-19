import { useTranslation } from 'react-i18next';
import type { PublicShare } from '../../api/types';
import { DetailTime } from '../../components/TimeText';
import { browserTimeZone, formatNumber } from '../../i18n/format';

/**
 * Until when and how often a file can be downloaded, in one line under the
 * download button; nothing for a file without these limits.
 */
export function ShareConditions({ share }: { share: PublicShare }) {
    const { t, i18n } = useTranslation();
    const zone = browserTimeZone() ?? 'UTC';
    if (share.expires_at === null && share.downloads_remaining === null) {
        return null;
    }
    return (
        <dl className='flex flex-wrap justify-center gap-x-8 gap-y-1 text-base'>
            {share.expires_at !== null && (
                <div>
                    <dt className='inline text-muted'>{t('download.expiry')}</dt>{' '}
                    <dd className='inline-block'>
                        <DetailTime value={share.expires_at} timeZone={zone} />
                    </dd>
                </div>
            )}
            {share.downloads_remaining !== null && (
                <div>
                    <dt className='inline text-muted'>{t('download.remaining')}</dt>{' '}
                    <dd className='inline'>{formatNumber(share.downloads_remaining, i18n.language)}</dd>
                </div>
            )}
        </dl>
    );
}
