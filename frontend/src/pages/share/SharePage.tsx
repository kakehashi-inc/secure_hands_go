import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useLocation, useParams } from 'react-router';
import { api, isApiError } from '../../api/client';
import { useQuery } from '../../api/query';
import type { PublicShare, PublicShareLocked } from '../../api/types';
import { Button, buttonClass } from '../../components/Button';
import { TextField } from '../../components/Field';
import { InlineAlert } from '../../components/InlineAlert';
import { LoadError, Skeleton } from '../../components/Loading';
import { FocusCard } from '../../components/FocusCard';
import { CARD, FOCUS_FORM } from '../../components/styles';
import { useDocumentTitle } from '../../hooks/useDocumentTitle';
import { formatBytes } from '../../i18n/format';
import { errorMessage } from '../../lib/errors';
import { typeIcon, mimeCategory } from '../../lib/fileState';
import { SwProbe } from '../../sw/SwProbe';
import { E2EShareDetails } from './E2EShareDetails';
import { ShareConditions } from './ShareConditions';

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
        <FocusCard icon='lock' title={t('download.locked')}>
            <form
                noValidate
                className={FOCUS_FORM}
                onSubmit={e => {
                    e.preventDefault();
                    void submit();
                }}
            >
                <TextField
                    label={t('download.password')}
                    type='password'
                    autoComplete='off'
                    value={password}
                    onChange={e => setPassword(e.currentTarget.value)}
                    error={error}
                    autoFocus
                />
                <Button variant='primary' size='lg' type='submit' busy={busy} className='w-full'>
                    {t('download.unlock')}
                </Button>
            </form>
        </FocusCard>
    );
}

/** The name and size of a file, the download button and its conditions. */
function ShareDetails({ share, onSaved }: { share: PublicShare; onSaved: () => void }) {
    const { t, i18n } = useTranslation();
    if (share.e2e) {
        return <E2EShareDetails share={share} onSaved={onSaved} />;
    }
    return (
        <FocusCard
            icon={typeIcon(mimeCategory(share.content_type))}
            title={share.name}
            subtitle={formatBytes(share.size, i18n.language)}
        >
            {share.downloads_remaining === 1 && <InlineAlert tone='warning'>{t('download.lastOne')}</InlineAlert>}
            <a href={share.download_url} className={buttonClass('primary', 'lg')} download>
                {t('download.button')}
            </a>
            <ShareConditions share={share} />
        </FocusCard>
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
            <FocusCard icon='link_off' title={t('download.unavailable')}>
                <p className='text-base'>{t('download.unavailableHelp')}</p>
            </FocusCard>
        ) : (
            <FocusCard icon='error_outline' title={t('page.share')}>
                {isApiError(error, 'rate_limited') ? (
                    <InlineAlert tone='danger'>{errorMessage(t, error)}</InlineAlert>
                ) : (
                    <LoadError error={error} retry={refetch} />
                )}
            </FocusCard>
        );
    } else if (data === undefined) {
        body = (
            <div className={`p-10 ${CARD}`}>
                <h1 className='sr-only'>{t('page.share')}</h1>
                <Skeleton lines={4} />
            </div>
        );
    } else if (data.password_required) {
        body = <UnlockForm token={token} onUnlocked={refetch} />;
    } else {
        body = <ShareDetails share={data} onSaved={refetch} />;
    }
    return (
        <>
            {body}
            {probe && <SwProbe />}
        </>
    );
}
