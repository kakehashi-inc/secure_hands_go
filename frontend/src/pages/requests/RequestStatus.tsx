import { useTranslation } from 'react-i18next';
import type { FileRequest } from '../../api/types';
import { Badge, type BadgeTone } from '../../components/Badge';
import { Icon } from '../../components/Icon';
import { ListTime, RelativeTime } from '../../components/TimeText';
import { useNow } from '../../hooks/useNow';
import { useMe } from '../../session/session';

const STATUS_TONES: Record<FileRequest['status'], BadgeTone> = {
    accepting: 'success',
    stopped: 'warning',
    expired: 'danger',
};

/**
 * The state of a link (accepting, stopped or expired), with the marks for
 * a link without an access password and for a link whose E2E key should be
 * made again.
 */
export function RequestStatusBadges({ request }: { request: FileRequest }) {
    const { t } = useTranslation();
    return (
        <span className='inline-flex flex-wrap items-center gap-1'>
            <Badge tone={STATUS_TONES[request.status]}>{t(`requests.status.${request.status}`)}</Badge>
            {!request.has_password && (
                <Badge tone='warning' title={t('requests.noPasswordNote')}>
                    <Icon name='lock_open' className='mr-0.5 text-sm' />
                    {t('requests.noPassword')}
                </Badge>
            )}
            {request.e2e_rekey_suggested_at !== null && (
                <Badge tone='warning'>
                    <Icon name='key' className='mr-0.5 text-sm' />
                    {t('requests.rekeySuggested')}
                </Badge>
            )}
        </span>
    );
}

/** The expiry of a link: relative and absolute, "No expiry" or "Expired". */
export function RequestExpiry({ request }: { request: Pick<FileRequest, 'expires_at'> }) {
    const { t } = useTranslation();
    const me = useMe();
    const now = useNow();
    if (request.expires_at === null) {
        return <span>{t('files.noExpiry')}</span>;
    }
    if (Date.parse(request.expires_at) <= now) {
        return (
            <span className='text-danger'>
                {t('files.expired')}{' '}
                <span className='text-xs text-muted'>
                    (<ListTime value={request.expires_at} timeZone={me.timezone} />)
                </span>
            </span>
        );
    }
    return (
        <span className='inline-flex flex-wrap items-center gap-x-1'>
            <RelativeTime value={request.expires_at} timeZone={me.timezone} />
            <span className='text-xs text-muted'>
                (<ListTime value={request.expires_at} timeZone={me.timezone} />)
            </span>
        </span>
    );
}
