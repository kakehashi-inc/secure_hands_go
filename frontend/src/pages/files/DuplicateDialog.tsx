import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useLocation, useNavigate } from 'react-router';
import { api, ApiError } from '../../api/client';
import { invalidate } from '../../api/query';
import { useSystemConfig } from '../../api/system';
import type { E2EEnvelope, FileItem, SystemConfig } from '../../api/types';
import { Button } from '../../components/Button';
import { CountLimit } from '../../components/CountLimit';
import { Dialog } from '../../components/Dialog';
import { useUnlockPrompt } from '../../components/E2EUnlockDialog';
import { ExpiryLimit } from '../../components/ExpiryLimit';
import { FieldRow } from '../../components/FieldRow';
import { InlineAlert } from '../../components/InlineAlert';
import { OwnerRow } from '../../components/OwnerRow';
import { useToast } from '../../components/Toast';
import { E2EError } from '../../crypto/envelope';
import { openFileKey } from '../../e2e/fileKeys';
import { getUnlocked } from '../../e2e/keyState';
import { useOpenedFile } from '../../e2e/openedFile';
import { ownerEnvelope, type EnvelopeOwner } from '../../e2e/ownerEnvelope';
import { useNow } from '../../hooks/useNow';
import { formatBytes } from '../../i18n/format';
import { errorMessage } from '../../lib/errors';
import {
    countInputOf,
    expiryInputAt,
    expiryInputOf,
    readExpiry,
    sameCount,
    sameExpiry,
    wholeNumber,
} from '../../lib/limitInput';
import {
    destinationFields,
    maxDownloads,
    maxExpiryDays,
    maxExpirySeconds,
    startDownloads,
    startExpiryDays,
    type Destination,
} from '../../lib/uploadSettings';
import { hasPermission, useMe } from '../../session/session';
import { useGroupOptions } from './UploadPanel';

/**
 * Asks for the expiry, download limit and owner of a copy of a file and
 * makes it. It starts with the values of the source, or with no limits
 * (the starting values where the site requires one) when the source has
 * none left (a received file, an expired one, one without downloads
 * left). The copy of an end-to-end file gets an
 * owner envelope made in the browser for its owner (asking to unlock the
 * E2E key when needed).
 */
export function DuplicateDialog({ file, onClose }: { file: FileItem; onClose: () => void }) {
    const config = useSystemConfig();
    if (config.data === undefined) {
        return null;
    }
    return <DuplicateForm file={file} config={config.data} onClose={onClose} />;
}

function DuplicateForm({ file, config, onClose }: { file: FileItem; config: SystemConfig; onClose: () => void }) {
    const { t, i18n } = useTranslation();
    const me = useMe();
    const toast = useToast();
    const navigate = useNavigate();
    const { search } = useLocation();
    const policy = config.limits;
    const { groups } = useGroupOptions(me);
    const canShared = hasPermission(me, 'shared.manage');
    const [now] = useState(() => Date.now());
    const clock = useNow();

    const expiryLeft = file.expires_at === null ? policy.allow_no_expiry : Date.parse(file.expires_at) > now;
    const keepExpiry = !file.received && expiryLeft;
    const expiryCapped =
        keepExpiry && file.expires_at !== null && Date.parse(file.expires_at) - now > maxExpirySeconds(policy) * 1000;
    const downloadsLeft =
        file.downloads_remaining === null ? policy.allow_unlimited_downloads : file.downloads_remaining > 0;
    const keepDownloads = !file.received && downloadsLeft;
    const downloadsCapped =
        keepDownloads && file.downloads_remaining !== null && file.downloads_remaining > maxDownloads(policy);

    const [startExpiry] = useState(() => {
        if (!keepExpiry) {
            return expiryInputOf(policy.allow_no_expiry ? null : startExpiryDays(policy), policy);
        }
        const max = new Date(now + maxExpirySeconds(policy) * 1000).toISOString();
        return expiryInputAt(expiryCapped ? max : file.expires_at, policy, me.timezone);
    });
    const [startCount] = useState(() => {
        if (!keepDownloads) {
            return countInputOf(
                policy.allow_unlimited_downloads ? null : startDownloads(policy),
                startDownloads(policy)
            );
        }
        const left = file.downloads_remaining;
        return countInputOf(left === null ? null : Math.min(left, maxDownloads(policy)), startDownloads(policy));
    });
    const [expiry, setExpiry] = useState(startExpiry);
    const [downloads, setDownloads] = useState(startCount);
    const [submitted, setSubmitted] = useState(false);
    const [destination, setDestination] = useState<Destination>({ kind: 'mine' });
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState<unknown>(null);
    const unlock = useUnlockPrompt();
    const opened = useOpenedFile(file.e2e ? file : null);
    const displayName = file.e2e ? (opened.status === 'open' ? opened.meta.name : t('files.encryptedName')) : file.name;

    // Values that were not changed are left to the server, which takes those of the source.
    const keptExpiry = keepExpiry && sameExpiry(expiry, startExpiry);
    const keptDownloads = keepDownloads && sameCount(downloads, startCount);
    const limit = keptExpiry ? {} : readExpiry(expiry, policy, me.timezone, clock);
    const count = downloads.on ? wholeNumber(downloads.count, 1, maxDownloads(policy)) : null;
    const countOk = keptDownloads || !downloads.on || count !== null;

    // The owner envelope of the copy of an end-to-end file; null when it cannot be made (the reason is set).
    const copyEnvelope = async (): Promise<E2EEnvelope | null> => {
        if (getUnlocked() === null && (await unlock.ask()) === null) {
            return null;
        }
        const r = await openFileKey(file);
        if ('problem' in r) {
            setError(new E2EError('key_mismatch'));
            return null;
        }
        const owner: EnvelopeOwner =
            destination.kind === 'group'
                ? {
                      kind: 'group',
                      groupId: destination.groupId,
                      member: me.groups.some(g => g.id === destination.groupId),
                  }
                : { kind: 'user' };
        const envelope = await ownerEnvelope(r.key, owner, true);
        if (envelope === null) {
            setError(new ApiError(409, 'state_conflict', { reason: 'e2e_key_required' }));
        }
        return envelope;
    };

    const submit = async () => {
        if (typeof limit === 'string' || !countOk) {
            setSubmitted(true);
            return;
        }
        setBusy(true);
        setError(null);
        try {
            const body = {
                ...limit,
                ...(keptDownloads
                    ? {}
                    : count === null
                      ? { unlimited_downloads: true }
                      : { downloads_remaining: count }),
                ...destinationFields(destination),
            };
            const e2e = file.e2e ? await copyEnvelope() : undefined;
            if (e2e === null) {
                return;
            }
            const copy = await api<FileItem>(`/files/${file.id}/duplicate`, {
                method: 'POST',
                body: e2e === undefined ? body : { ...body, e2e },
            });
            invalidate('files');
            invalidate('me');
            toast.success(t('duplicate.done', { name: file.e2e ? displayName : copy.name }));
            onClose();
            navigate({ pathname: `/files/${copy.id}`, search });
        } catch (e) {
            setError(e);
        } finally {
            setBusy(false);
        }
    };

    return (
        <>
            <Dialog
                open
                size='lg'
                title={t('duplicate.title')}
                onClose={onClose}
                onSubmit={e => {
                    e.preventDefault();
                    void submit();
                }}
                footer={
                    <>
                        <Button onClick={onClose}>{t('common.cancel')}</Button>
                        <Button variant='primary' type='submit' busy={busy}>
                            {t('duplicate.submit')}
                        </Button>
                    </>
                }
            >
                <p className='text-sm wrap-anywhere' dir='auto'>
                    {t('duplicate.description', { name: displayName, size: formatBytes(file.size, i18n.language) })}
                </p>
                <FieldRow label={t('limits.label')}>
                    <div className='flex flex-wrap items-start gap-x-6 gap-y-2'>
                        <ExpiryLimit
                            value={expiry}
                            onChange={setExpiry}
                            policy={policy}
                            timeZone={me.timezone}
                            submitted={submitted}
                            unchanged={keptExpiry}
                        />
                        <CountLimit
                            label={t('limits.downloads')}
                            value={downloads}
                            onChange={setDownloads}
                            max={maxDownloads(policy)}
                            unit={t('limits.unitTimes', { count: Number(downloads.count) })}
                            required={!policy.allow_unlimited_downloads}
                            submitted={submitted}
                            unchanged={keptDownloads}
                        />
                    </div>
                    {expiryCapped && (
                        <p className='mt-1 text-sm text-muted'>
                            {t('duplicate.expiryCapped', { count: maxExpiryDays(policy) })}
                        </p>
                    )}
                    {downloadsCapped && (
                        <p className='mt-1 text-sm text-muted'>
                            {t('duplicate.downloadsCapped', { count: maxDownloads(policy) })}
                        </p>
                    )}
                </FieldRow>
                <OwnerRow value={destination} onChange={setDestination} groups={groups} canShared={canShared} />
                {file.has_password && <p className='text-sm text-muted'>{t('duplicate.passwordKept')}</p>}
                {error !== null && (
                    <InlineAlert tone='danger' live>
                        {errorMessage(t, error)}
                    </InlineAlert>
                )}
            </Dialog>
            {unlock.dialog}
        </>
    );
}
