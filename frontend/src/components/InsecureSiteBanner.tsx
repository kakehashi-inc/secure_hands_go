import { useTranslation } from 'react-i18next';
import { useSystemConfig } from '../api/system';
import { InlineAlert } from './InlineAlert';

/**
 * The warning at the top of the administration pages while the site is
 * reached over plain HTTP: the public URL is not HTTPS (no Service Worker
 * downloads) and this page is not a secure context either, so an http URL
 * of the local host shows no warning. It cannot be closed.
 */
export function InsecureSiteBanner() {
    const { t } = useTranslation();
    const { data: config } = useSystemConfig();
    if (config === undefined || config.features.service_worker_downloads || window.isSecureContext) {
        return null;
    }
    return (
        <InlineAlert tone='warning' className='mb-6'>
            {t('status.warnings.public_url_not_https')}
        </InlineAlert>
    );
}
