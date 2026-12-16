import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useLocation, useNavigate } from 'react-router';
import { api } from '../../api/client';
import { invalidate, useQuery } from '../../api/query';
import { useSystemConfig } from '../../api/system';
import type { FileItem, FilePage, SystemConfig } from '../../api/types';
import { Button } from '../../components/Button';
import { Dialog } from '../../components/Dialog';
import { EMAIL_INPUT, RadioGroup, SelectField, TextField } from '../../components/Field';
import { InlineAlert } from '../../components/InlineAlert';
import { Skeleton } from '../../components/Loading';
import { useToast } from '../../components/Toast';
import { useNow } from '../../hooks/useNow';
import { formatBytes, formatNumber } from '../../i18n/format';
import { EMPTY_DATE_TIME, readDateTime, type DateTimeValue } from '../../lib/dateTimeInput';
import { errorMessage } from '../../lib/errors';
import { transferTargets, type RightsFile } from '../../lib/fileRights';
import { fileEncryption } from '../../lib/fileState';
import {
    DAY_SECONDS,
    destinationFields,
    downloadsFields,
    expiryDateProblem,
    expiryFields,
    maxDownloads,
    maxExpirySeconds,
    validDownloadCount,
    type Destination,
} from '../../lib/uploadSettings';
import { hasPermission, useMe } from '../../session/session';
import { DestinationField, DownloadsField, downloadsFromCode, expiryFromCode, ExpiryField } from './LimitFields';
import { useGroupOptions } from './UploadPanel';

/** The option of a field that keeps the value of the source file. */
const KEEP = 'keep';

/**
 * Asks for the expiry, download limit and owner of a copy of a file and
 * makes it. The values of the source are kept unless the source has none
 * left (a received file, an expired one, one without downloads left), in
 * which case they must be chosen.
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

    const [expiry, setExpiry] = useState(keepExpiry ? KEEP : '');
    const [custom, setCustom] = useState<DateTimeValue>(EMPTY_DATE_TIME);
    const [downloads, setDownloads] = useState(keepDownloads ? KEEP : '');
    const [count, setCount] = useState('');
    const [destination, setDestination] = useState<Destination>({ kind: 'mine' });
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState<unknown>(null);

    const customAt = expiry === 'custom' ? readDateTime(custom, me.timezone) : null;
    const problem = customAt instanceof Date ? expiryDateProblem(customAt, policy, clock) : null;
    const expiryChoice = expiryFromCode(expiry);
    const downloadsChoice = downloadsFromCode(downloads, count);
    const expiryOk =
        expiry === KEEP ||
        (expiryChoice !== null && (expiry !== 'custom' || (customAt instanceof Date && problem === null)));
    const downloadsOk =
        downloads === KEEP ||
        (downloadsChoice !== null &&
            (downloadsChoice.kind === 'unlimited' || validDownloadCount(downloadsChoice.count, policy)));

    const submit = async () => {
        if (!expiryOk || !downloadsOk) {
            return;
        }
        setBusy(true);
        setError(null);
        try {
            const body = {
                ...(expiryChoice !== null
                    ? expiryFields(expiryChoice, customAt instanceof Date ? customAt : null)
                    : {}),
                ...(downloadsChoice !== null && downloads !== KEEP ? downloadsFields(downloadsChoice) : {}),
                ...destinationFields(destination),
            };
            const copy = await api<FileItem>(`/files/${file.id}/duplicate`, { method: 'POST', body });
            invalidate('files');
            invalidate('me');
            toast.success(t('duplicate.done', { name: copy.name }));
            onClose();
            navigate({ pathname: `/files/${copy.id}`, search });
        } catch (e) {
            setError(e);
        } finally {
            setBusy(false);
        }
    };

    const keepExpiryLabel = file.expires_at === null ? t('duplicate.keepNoExpiry') : t('duplicate.keepExpiry');
    const keepDownloadsLabel =
        file.downloads_remaining === null
            ? t('duplicate.keepUnlimited')
            : t('duplicate.keepDownloads', {
                  count: file.downloads_remaining,
                  value: formatNumber(file.downloads_remaining, i18n.language),
              });

    return (
        <Dialog
            open
            title={t('duplicate.title')}
            onClose={onClose}
            onSubmit={e => {
                e.preventDefault();
                void submit();
            }}
            footer={
                <>
                    <Button onClick={onClose}>{t('common.cancel')}</Button>
                    <Button variant='primary' type='submit' busy={busy} disabled={!expiryOk || !downloadsOk}>
                        {t('duplicate.submit')}
                    </Button>
                </>
            }
        >
            <p className='text-sm break-words' dir='auto'>
                {t('duplicate.description', { name: file.name, size: formatBytes(file.size, i18n.language) })}
            </p>
            {(!keepExpiry || !keepDownloads) && <InlineAlert tone='info'>{t('duplicate.required')}</InlineAlert>}
            {expiryCapped && (
                <p className='text-xs text-muted'>
                    {t('duplicate.expiryCapped', { count: Math.floor(maxExpirySeconds(policy) / DAY_SECONDS) })}
                </p>
            )}
            <ExpiryField
                policy={policy}
                code={expiry}
                onCode={setExpiry}
                custom={custom}
                onCustom={setCustom}
                timeZone={me.timezone}
                extra={keepExpiry ? [{ value: KEEP, label: keepExpiryLabel }] : []}
                error={
                    problem === 'tooSoon'
                        ? t('limits.tooSoon')
                        : problem === 'tooLate'
                          ? t('limits.tooLate', { count: Math.floor(maxExpirySeconds(policy) / DAY_SECONDS) })
                          : null
                }
            />
            {downloadsCapped && (
                <p className='text-xs text-muted'>{t('duplicate.downloadsCapped', { count: maxDownloads(policy) })}</p>
            )}
            <DownloadsField
                policy={policy}
                code={downloads}
                onCode={setDownloads}
                count={count}
                onCount={setCount}
                extra={keepDownloads ? [{ value: KEEP, label: keepDownloadsLabel }] : []}
                error={
                    downloads === 'custom' && count !== '' && downloadsChoice === null ? t('limits.countInvalid') : null
                }
            />
            <DestinationField value={destination} onChange={setDestination} groups={groups} canShared={canShared} />
            {file.has_password && <p className='text-xs text-muted'>{t('duplicate.passwordKept')}</p>}
            {error !== null && (
                <InlineAlert tone='danger' live>
                    {errorMessage(t, error)}
                </InlineAlert>
            )}
        </Dialog>
    );
}

type TransferTarget = 'me' | 'group' | 'user';

/**
 * Changes the owner of a file, or of the file request link whose transfer
 * path is given, to one of the owners the user may give it: the user, a
 * group, or (admins) another user by email address.
 */
export function TransferDialog({
    file,
    path = `/files/${file.id}/transfer`,
    onClose,
    onDone,
}: {
    file: RightsFile & { id: number };
    /** The API path of the transfer. */
    path?: string;
    onClose: () => void;
    onDone: () => void;
}) {
    const { t } = useTranslation();
    const me = useMe();
    const toast = useToast();
    const { groups } = useGroupOptions(me);
    const allowed = transferTargets(me, file, groups);
    const targetGroups = allowed.groups;
    const options: { value: TransferTarget; label: string }[] = [];
    if (allowed.me) {
        options.push({ value: 'me', label: t('transfer.toMe') });
    }
    if (targetGroups.length > 0) {
        options.push({ value: 'group', label: t('transfer.toGroup') });
    }
    if (allowed.user) {
        options.push({ value: 'user', label: t('transfer.toUser') });
    }
    const [target, setTarget] = useState<TransferTarget>(options[0]?.value ?? 'me');
    const [groupId, setGroupId] = useState(targetGroups[0]?.id ?? 0);
    const [email, setEmail] = useState('');
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState<unknown>(null);

    const submit = async () => {
        setBusy(true);
        setError(null);
        try {
            const body =
                target === 'me'
                    ? { owner_user_id: me.id }
                    : target === 'group'
                      ? { owner_group_id: groupId || targetGroups[0]?.id }
                      : { owner_email: email.trim() };
            await api(path, { method: 'POST', body });
            invalidate('files');
            invalidate('requests');
            invalidate('me');
            toast.success(t('transfer.done'));
            onDone();
        } catch (e) {
            setError(e);
        } finally {
            setBusy(false);
        }
    };

    return (
        <Dialog
            open
            title={t('transfer.title')}
            onClose={onClose}
            onSubmit={e => {
                e.preventDefault();
                void submit();
            }}
            footer={
                <>
                    <Button onClick={onClose}>{t('common.cancel')}</Button>
                    <Button
                        variant='primary'
                        type='submit'
                        busy={busy}
                        disabled={options.length === 0 || (target === 'user' && email.trim() === '')}
                    >
                        {t('transfer.submit')}
                    </Button>
                </>
            }
        >
            {options.length === 0 ? (
                <p className='text-sm text-muted'>{t('transfer.nothing')}</p>
            ) : (
                <>
                    <RadioGroup<TransferTarget>
                        legend={t('transfer.target')}
                        name='transfer-target'
                        value={target}
                        options={options}
                        onChange={setTarget}
                    />
                    {target === 'group' && (
                        <SelectField
                            label={t('limits.group')}
                            value={String(groupId)}
                            onChange={e => setGroupId(Number(e.currentTarget.value))}
                        >
                            {targetGroups.map(g => (
                                <option key={g.id} value={g.id}>
                                    {g.name}
                                </option>
                            ))}
                        </SelectField>
                    )}
                    {target === 'user' && (
                        <TextField
                            label={t('transfer.email')}
                            {...EMAIL_INPUT}
                            value={email}
                            onChange={e => setEmail(e.currentTarget.value)}
                        />
                    )}
                    <p className='text-xs text-muted'>{t('transfer.note')}</p>
                </>
            )}
            {error !== null && (
                <InlineAlert tone='danger' live>
                    {errorMessage(t, error)}
                </InlineAlert>
            )}
        </Dialog>
    );
}

/**
 * Replaces the content of a file with that of another file of the user,
 * found by its name. The other file stays.
 */
export function ReplaceFromFileDialog({
    file,
    onClose,
    onDone,
}: {
    file: FileItem;
    onClose: () => void;
    onDone: (f: FileItem) => void;
}) {
    const { t, i18n } = useTranslation();
    const toast = useToast();
    const [q, setQ] = useState('');
    const [term, setTerm] = useState('');
    const [source, setSource] = useState<number | null>(null);
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState<unknown>(null);
    const { data } = useQuery<FilePage>(`files?scope=mine&q=${encodeURIComponent(term)}&limit=20`, () =>
        api<FilePage>('/files', { query: { scope: 'mine', q: term.trim(), limit: 20 } })
    );
    const candidates = (data?.items ?? []).filter(f => f.id !== file.id && !f.e2e);

    const submit = async () => {
        if (source === null) {
            return;
        }
        setBusy(true);
        setError(null);
        try {
            const updated = await api<FileItem>(`/files/${file.id}/replace`, {
                method: 'POST',
                body: { source_file_id: source },
            });
            invalidate('files');
            invalidate('me');
            toast.success(t('replace.done'));
            onDone(updated);
        } catch (e) {
            setError(e);
        } finally {
            setBusy(false);
        }
    };

    return (
        <Dialog
            open
            wide
            title={t('replace.fromFileTitle')}
            onClose={onClose}
            onSubmit={e => {
                e.preventDefault();
                void submit();
            }}
            footer={
                <>
                    <Button onClick={onClose}>{t('common.cancel')}</Button>
                    <Button variant='primary' type='submit' busy={busy} disabled={source === null}>
                        {t('replace.submit')}
                    </Button>
                </>
            }
        >
            <div className='flex items-end gap-2'>
                <TextField
                    label={t('replace.searchMine')}
                    type='search'
                    value={q}
                    onChange={e => setQ(e.currentTarget.value)}
                    onKeyDown={e => {
                        if (e.key === 'Enter') {
                            e.preventDefault();
                            setTerm(q);
                        }
                    }}
                    fieldClassName='min-w-0 flex-1'
                />
                <Button onClick={() => setTerm(q)}>{t('filters.find')}</Button>
            </div>
            {data === undefined ? (
                <Skeleton lines={3} />
            ) : candidates.length === 0 ? (
                <p className='text-sm text-muted'>{t('replace.noCandidates')}</p>
            ) : (
                <RadioGroup<string>
                    legend={t('replace.source')}
                    name='replace-source'
                    value={source === null ? '' : String(source)}
                    onChange={v => setSource(Number(v))}
                    options={candidates.map(f => ({
                        value: String(f.id),
                        label: (
                            <span dir='auto' className='break-all'>
                                {f.name}
                            </span>
                        ),
                        description: t('replace.sourceDescription', {
                            size: formatBytes(f.size, i18n.language),
                            encryption: t(`filters.encryptions.${fileEncryption(f)}`),
                        }),
                    }))}
                />
            )}
            <p className='text-xs text-muted'>
                {t('replace.keeps')} {t('replace.keepsEncryption')}
            </p>
            {error !== null && (
                <InlineAlert tone='danger' live>
                    {errorMessage(t, error)}
                </InlineAlert>
            )}
        </Dialog>
    );
}
