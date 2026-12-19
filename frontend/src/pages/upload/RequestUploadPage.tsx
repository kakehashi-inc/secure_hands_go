import { useEffect, useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { useParams } from 'react-router';
import { apiFetch, isApiError } from '../../api/client';
import { invalidate, useQuery } from '../../api/query';
import type { PublicRequest, PublicRequestLocked } from '../../api/types';
import { Button } from '../../components/Button';
import { TextField } from '../../components/Field';
import { Icon } from '../../components/Icon';
import { InlineAlert } from '../../components/InlineAlert';
import { LoadError, Skeleton } from '../../components/Loading';
import { FocusCard } from '../../components/FocusCard';
import { CARD, FOCUS_FORM } from '../../components/styles';
import { DetailTime } from '../../components/TimeText';
import { e2eCryptoAvailable } from '../../e2e/save';
import { browserUploaderKeys, pruneUploaderKeys } from '../../e2e/uploaderKeys';
import { useDocumentTitle } from '../../hooks/useDocumentTitle';
import { browserTimeZone, formatBytes, formatNumber } from '../../i18n/format';
import { errorMessage } from '../../lib/errors';
import { MyFilesSection } from './MyFilesSection';
import { publicQueue, publicRequestKey, usePublicQueue } from './publicQueue';
import { SendForm } from './SendForm';
import { SendQueue } from './SendQueue';

/**
 * The password form of a link with an access password; relocked tells that
 * the link asks for it again after it was open on this page.
 */
function UnlockForm({ token, title, relocked }: { token: string; title: string; relocked: boolean }) {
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
            await apiFetch(`/public/requests/${encodeURIComponent(token)}/unlock`, {
                method: 'POST',
                body: { password },
                anonymous: true,
            });
            invalidate(publicRequestKey(token));
        } catch (e) {
            setError(errorMessage(t, e));
        } finally {
            setBusy(false);
        }
    };
    return (
        <FocusCard icon='lock' title={title} subtitle={relocked ? undefined : t('requestUpload.locked')}>
            <form
                noValidate
                className={FOCUS_FORM}
                onSubmit={e => {
                    e.preventDefault();
                    void submit();
                }}
            >
                {relocked && <InlineAlert tone='warning'>{t('requestUpload.relocked')}</InlineAlert>}
                <TextField
                    label={t('requests.form.password')}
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

/** Whose link it is, until when it takes files and what it still takes, in one line; a value without a limit is left out. */
function RequestConditions({ request }: { request: PublicRequest }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const zone = browserTimeZone() ?? 'UTC';
    const entry = (label: string, value: ReactNode) => (
        <div>
            <dt className='inline text-muted'>{label}</dt> <dd className='inline-block max-w-full'>{value}</dd>
        </div>
    );
    return (
        <dl className='flex max-w-full flex-wrap justify-center gap-x-8 gap-y-1 text-base wrap-anywhere'>
            {entry(t('requestUpload.owner'), <span dir='auto'>{request.owner_name}</span>)}
            {request.expires_at !== null &&
                entry(t('requestUpload.until'), <DetailTime value={request.expires_at} timeZone={zone} />)}
            {request.max_file_bytes !== null &&
                entry(t('requestUpload.maxFileBytes'), formatBytes(request.max_file_bytes, lang))}
            {request.remaining_files !== null &&
                entry(
                    t('requestUpload.remaining'),
                    t('requests.files', {
                        count: request.remaining_files,
                        value: formatNumber(request.remaining_files, lang),
                    })
                )}
        </dl>
    );
}

/** How the files that are sent through a link are encrypted. */
function EncryptionNote({ request }: { request: PublicRequest }) {
    const { t } = useTranslation();
    if (!request.e2e && !request.server_encryption) {
        return null;
    }
    return (
        <div className='space-y-1 text-sm text-muted'>
            <p className='flex items-start justify-center gap-1.5 text-left'>
                <Icon name='lock' className='text-lg' />
                {t(request.e2e ? 'requestUpload.e2e' : 'requestUpload.encrypted')}
            </p>
            {request.e2e && browserUploaderKeys() === null && (
                <p className='text-warning'>{t('requestUpload.e2eNoStorage')}</p>
            )}
        </div>
    );
}

/** The link after the password (or without one): its note and conditions, the sending, and the sent files below. */
function OpenRequest({ request, token }: { request: PublicRequest; token: string }) {
    const { t } = useTranslation();
    const view = usePublicQueue(token);
    const running = view.rows.filter(r => r.state !== 'done' && r.state !== 'failed' && r.state !== 'cancelled');
    const slots = request.remaining_files === null ? null : Math.max(request.remaining_files - running.length, 0);
    // After a batch is sent the summary replaces the form until "Send more" clears it; files chosen meanwhile stay.
    const sentAll = !view.active && view.rows.some(r => r.state === 'done');
    const problem = !request.e2e
        ? null
        : !e2eCryptoAvailable()
          ? t('requestUpload.e2eUnsupported')
          : request.e2e_key === null
            ? t('requestUpload.e2eNoKey')
            : null;
    return (
        <div className='space-y-6'>
            <FocusCard title={request.title}>
                {request.note !== '' && (
                    <p className='max-w-full text-left text-base wrap-anywhere whitespace-pre-wrap' dir='auto'>
                        {request.note}
                    </p>
                )}
                <RequestConditions request={request} />
                <SendQueue
                    view={view}
                    token={token}
                    onMore={request.remaining_files !== 0 ? () => publicQueue(token).clearDone() : null}
                />
                {problem !== null ? (
                    <InlineAlert tone='warning'>{problem}</InlineAlert>
                ) : request.remaining_files === 0 ? (
                    <InlineAlert>{t('requestUpload.full')}</InlineAlert>
                ) : (
                    <SendForm request={request} queue={publicQueue(token)} slots={slots} folded={sentAll} />
                )}
                {problem === null && <EncryptionNote request={request} />}
            </FocusCard>
            {/* Asking for the files of a visitor without any counts as a guess on the server. */}
            {request.has_my_files && (
                <MyFilesSection token={token} e2e={request.e2e} blobMax={request.e2e_blob_max_bytes} />
            )}
        </div>
    );
}

/**
 * /r/:token: the upload page of a file request link for anyone who knows
 * the URL. A link with an access password shows only its title and the
 * password field until it is unlocked; the acceptance cookie
 * of the unlock keeps it open across reloads and tabs. A link that does not
 * accept files shows one notice whatever the reason. Times are in the time
 * zone of the browser.
 */
export function RequestUploadPage() {
    const { t } = useTranslation();
    const { token = '' } = useParams();
    const { data, error, refetch } = useQuery<PublicRequest | PublicRequestLocked>(
        token === '' ? null : publicRequestKey(token),
        async () => {
            const res = await apiFetch<PublicRequest | PublicRequestLocked>(
                `/public/requests/${encodeURIComponent(token)}`,
                { anonymous: true }
            );
            return res.data;
        }
    );
    // The link that was open on this page: asking for its password after that means that its settings changed.
    const [opened, setOpened] = useState<string | null>(null);
    if (data !== undefined && !data.password_required && opened !== token) {
        setOpened(token);
    }
    useDocumentTitle(data?.title ?? t('page.requestUpload'));
    // The file keys kept for a link that is gone are of no use any more.
    const gone = error !== undefined && isApiError(error, 'not_found');
    useEffect(() => {
        const store = gone ? browserUploaderKeys() : null;
        if (store !== null) {
            void pruneUploaderKeys(store, token, null).catch(() => undefined);
        }
    }, [gone, token]);

    if (error !== undefined && data === undefined) {
        return gone ? (
            <FocusCard icon='link_off' title={t('requestUpload.unavailable')}>
                <p className='text-base'>{t('requestUpload.unavailableHelp')}</p>
            </FocusCard>
        ) : (
            <FocusCard icon='error_outline' title={t('page.requestUpload')}>
                {isApiError(error, 'rate_limited') ? (
                    <InlineAlert tone='danger'>{errorMessage(t, error)}</InlineAlert>
                ) : (
                    <LoadError error={error} retry={refetch} />
                )}
            </FocusCard>
        );
    }
    if (data === undefined) {
        return (
            <div className={`p-10 ${CARD}`}>
                <h1 className='sr-only'>{t('page.requestUpload')}</h1>
                <Skeleton lines={4} />
            </div>
        );
    }
    if (data.password_required) {
        return <UnlockForm token={token} title={data.title} relocked={opened === token} />;
    }
    return <OpenRequest request={data} token={token} />;
}
