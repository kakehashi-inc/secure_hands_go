import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useLocation, useParams } from 'react-router';
import { api, isApiError } from '../../api/client';
import { useQuery } from '../../api/query';
import type { PublicShare, PublicShareLocked } from '../../api/types';
import { Button, buttonClass } from '../../components/Button';
import { TextField } from '../../components/Field';
import { Icon } from '../../components/Icon';
import { InlineAlert } from '../../components/InlineAlert';
import { LoadError, Skeleton } from '../../components/Loading';
import { CARD } from '../../components/styles';
import { RelativeTime, DetailTime } from '../../components/TimeText';
import { useDocumentTitle } from '../../hooks/useDocumentTitle';
import { browserTimeZone, formatBytes, formatNumber } from '../../i18n/format';
import { errorMessage } from '../../lib/errors';
import { typeIcon, mimeCategory } from '../../lib/fileState';
import { SwProbe } from '../../sw/SwProbe';
import { E2EShareDetails } from './E2EShareDetails';

/** The password form of a locked file. */
function UnlockForm({ token, onUnlocked }: { token: string; onUnlocked: () => void }) {
    const { t } = useTranslation();
    const [password, setPassword] = useState('');
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState<string | null>(null);
    const submit = async () => {
        if (password === '') {
            setError(t('download.passwordRequired'));
            return;
        }
        setBusy(true);
        setError(null);
        try {
            await api(`/public/shares/${encodeURIComponent(token)}/unlock`, {
                method: 'POST',
                body: { password },
                anonymous: true,
            });
            onUnlocked();
        } catch (e) {
            setError(errorMessage(t, e));
        } finally {
            setBusy(false);
        }
    };
    return (
        <form
            noValidate
            className='space-y-4'
            onSubmit={e => {
                e.preventDefault();
                void submit();
            }}
        >
            <p className='flex items-center gap-2 text-sm'>
                <Icon name='lock' className='text-xl text-muted' />
                {t('download.locked')}
            </p>
            <TextField
                label={t('download.password')}
                type='password'
                autoComplete='off'
                value={password}
                onChange={e => setPassword(e.currentTarget.value)}
                error={error}
                autoFocus
            />
            <Button variant='primary' type='submit' busy={busy} icon='lock_open'>
                {t('download.unlock')}
            </Button>
        </form>
    );
}

/** The expiry and the downloads left of a file, with a warning before the last download. */
function ShareLimits({ share }: { share: PublicShare }) {
    const { t, i18n } = useTranslation();
    const zone = browserTimeZone() ?? 'UTC';
    const remaining = share.downloads_remaining;
    return (
        <>
            <dl className='grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-2 text-sm'>
                <dt className='text-muted'>{t('download.expiry')}</dt>
                <dd>
                    {share.expires_at === null ? (
                        t('files.noExpiry')
                    ) : (
                        <>
                            <RelativeTime value={share.expires_at} timeZone={zone} />
                            <span className='block text-xs text-muted'>
                                <DetailTime value={share.expires_at} timeZone={zone} />
                            </span>
                        </>
                    )}
                </dd>
                <dt className='text-muted'>{t('download.remaining')}</dt>
                <dd>
                    {remaining === null
                        ? t('download.unlimited')
                        : t('download.remainingCount', {
                              count: remaining,
                              value: formatNumber(remaining, i18n.language),
                          })}
                </dd>
            </dl>
            {remaining === 1 && <InlineAlert tone='warning'>{t('download.lastOne')}</InlineAlert>}
        </>
    );
}

/** The name, size, expiry and downloads left of a file, with the download button. */
function ShareDetails({ share, onSaved }: { share: PublicShare; onSaved: () => void }) {
    const { t, i18n } = useTranslation();
    const zone = browserTimeZone() ?? 'UTC';
    if (share.e2e) {
        return (
            <E2EShareDetails share={share} onSaved={onSaved}>
                <ShareLimits share={share} />
                <p className='text-xs text-muted'>{t('download.timeZoneNote', { zone })}</p>
            </E2EShareDetails>
        );
    }
    return (
        <div className='space-y-5'>
            <div className='flex items-start gap-3'>
                <Icon name={typeIcon(mimeCategory(share.content_type))} className='text-4xl text-muted' />
                <div className='min-w-0'>
                    <p className='text-lg font-semibold break-all' dir='auto'>
                        {share.name}
                    </p>
                    <p className='text-sm text-muted'>{formatBytes(share.size, i18n.language)}</p>
                </div>
            </div>
            <ShareLimits share={share} />
            <a href={share.download_url} className={`${buttonClass('primary')} w-full sm:w-auto`} download>
                <Icon name='download' className='text-lg' />
                {t('download.button')}
            </a>
            <p className='text-xs text-muted'>{t('download.timeZoneNote', { zone })}</p>
        </div>
    );
}

/** /s/:token: the download page of a shared file, with the password form of a locked one. */
export function SharePage() {
    const { t } = useTranslation();
    const { hash } = useLocation();
    const { token = '' } = useParams();
    useDocumentTitle(t('page.share'));
    const probe = hash === '#sw-probe';
    const { data, error, refetch } = useQuery<PublicShare | PublicShareLocked>(
        probe || token === '' ? null : `public/shares/${token}`,
        () => api<PublicShare | PublicShareLocked>(`/public/shares/${encodeURIComponent(token)}`, { anonymous: true })
    );
    let body;
    if (probe) {
        body = null;
    } else if (error !== undefined && data === undefined) {
        body = isApiError(error, 'not_found') ? (
            <InlineAlert tone='warning'>{t('download.unavailable')}</InlineAlert>
        ) : isApiError(error, 'rate_limited') ? (
            <InlineAlert tone='danger'>{errorMessage(t, error)}</InlineAlert>
        ) : (
            <LoadError error={error} retry={refetch} />
        );
    } else if (data === undefined) {
        body = <Skeleton lines={4} />;
    } else if (data.password_required) {
        body = <UnlockForm token={token} onUnlocked={refetch} />;
    } else {
        body = <ShareDetails share={data} onSaved={refetch} />;
    }
    return (
        <>
            <h1 className='mb-6 text-2xl font-semibold tracking-tight'>{t('page.share')}</h1>
            {body !== null && <div className={`p-5 ${CARD}`}>{body}</div>}
            {probe && <SwProbe />}
        </>
    );
}
