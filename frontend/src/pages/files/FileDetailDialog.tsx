import { useRef, useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { useLocation, useNavigate, useParams } from 'react-router';
import { api, apiFetch, apiURL, type ApiResponse } from '../../api/client';
import { invalidate, useQuery } from '../../api/query';
import { useSystemConfig } from '../../api/system';
import type { FileItem, FileUpdate, Hotlink, SystemConfig } from '../../api/types';
import { Button, buttonClass } from '../../components/Button';
import { ConfirmDialog } from '../../components/ConfirmDialog';
import { CopyField } from '../../components/CopyField';
import { Dialog } from '../../components/Dialog';
import { RadioGroup, TextField } from '../../components/Field';
import { InlineAlert } from '../../components/InlineAlert';
import { LoadError, Skeleton } from '../../components/Loading';
import { OwnerLabel, UserRefLabel } from '../../components/OwnerLabel';
import { ServerEncryptionField } from '../../components/ServerEncryptionField';
import { ShareDialog } from '../../components/ShareDialog';
import { DetailTime } from '../../components/TimeText';
import { E2EField } from '../../components/E2EField';
import { E2EFilePanel } from '../../components/E2EFilePanel';
import { useUnlockPrompt } from '../../components/E2EUnlockDialog';
import { FileNameText } from '../../components/FileNameText';
import { useToast } from '../../components/Toast';
import { encodeLinkKey } from '../../crypto/envelope';
import { linkWithKey } from '../../e2e/linkKey';
import { renamedMeta, useOpenedFile } from '../../e2e/openedFile';
import { e2eCryptoAvailable } from '../../e2e/save';
import { prepareE2EUpload } from '../../e2e/upload';
import { resolveUploadTarget, type UploadTarget } from '../../e2e/uploadTarget';
import { useMyKey } from '../../e2e/userKeys';
import { useNow } from '../../hooks/useNow';
import { formatBytes } from '../../i18n/format';
import { EMPTY_DATE_TIME, readDateTime, type DateTimeValue } from '../../lib/dateTimeInput';
import { errorMessage } from '../../lib/errors';
import { fileRights, transferTargets } from '../../lib/fileRights';
import { fileEncryption, fileStatus, hotlinkCause, purgeAt } from '../../lib/fileState';
import {
    DAY_SECONDS,
    expiryDateProblem,
    maxExpirySeconds,
    replaceServerEncryption,
    serverEncryptionFields,
    utcTime,
    validDownloadCount,
} from '../../lib/uploadSettings';
import { useMe } from '../../session/session';
import { setQueuePanelOpen, uploadQueue } from '../../uploads/uploadQueue';
import { DownloadsText, ExpiryText } from './FileList';
import { DuplicateDialog, ReplaceFromFileDialog, TransferDialog } from './FileDialogs';
import { useFileActions } from './fileActions';
import { ReceivedFileDetail } from './ReceivedFileDetail';
import { DownloadsField, downloadsFromCode, expiryFromCode, ExpiryField } from './LimitFields';
import { useGroupOptions } from './UploadPanel';

/** The option of a limit field that keeps the current value. */
const KEEP = 'keep';

type PasswordAction = 'keep' | 'set' | 'remove';

/** A titled part of the detail. */
function Part({ title, children }: { title: string; children: ReactNode }) {
    return (
        <section className='space-y-3 border-t border-line pt-4 first:border-t-0 first:pt-0'>
            <h3 className='text-sm font-semibold'>{title}</h3>
            {children}
        </section>
    );
}

/** A row of the information list. */
function Info({ label, children }: { label: string; children: ReactNode }) {
    return (
        <>
            <dt className='text-muted'>{label}</dt>
            <dd className='min-w-0 break-words'>{children}</dd>
        </>
    );
}

/**
 * /files/:fileId: the detail of a file over the list, with its sharing,
 * limits, hotlink, the replacement of its content, its information and its
 * owner, or the detail of a received file. Only the actions the user may
 * take on the file are offered. Changes are saved with "Save" only;
 * closing with unsaved changes asks first.
 */
export function FileDetailDialog() {
    const { t } = useTranslation();
    const { fileId } = useParams();
    const navigate = useNavigate();
    const { search } = useLocation();
    const config = useSystemConfig();
    const id = Number(fileId);
    const { data, error, refetch } = useQuery<ApiResponse<FileItem>>(
        Number.isInteger(id) && id > 0 ? `files/${id}` : null,
        () => apiFetch<FileItem>(`/files/${id}`)
    );
    const close = () => navigate({ pathname: '/files', search });
    if (data === undefined || config.data === undefined) {
        return (
            <Dialog open wide title={t('detail.title')} onClose={close}>
                {error !== undefined ? <LoadError error={error} retry={refetch} /> : <Skeleton lines={6} />}
            </Dialog>
        );
    }
    if (data.data.received) {
        return <ReceivedFileDetail file={data.data} onClose={close} />;
    }
    return (
        <DetailForm
            key={`${data.data.id}:${data.etag ?? data.data.updated_at}`}
            file={data.data}
            etag={data.etag}
            config={config.data}
            onClose={close}
        />
    );
}

function DetailForm({
    file,
    etag,
    config,
    onClose,
}: {
    file: FileItem;
    etag: string | null;
    config: SystemConfig;
    onClose: () => void;
}) {
    const { t, i18n } = useTranslation();
    const me = useMe();
    const toast = useToast();
    const now = useNow();
    const actions = useFileActions();
    const { groups } = useGroupOptions(me);
    const lang = i18n.language;
    const policy = config.limits;
    const serverPolicy = config.encryption.server;
    const replaceInput = useRef<HTMLInputElement>(null);
    const [replaceServer, setReplaceServer] = useState(() =>
        replaceServerEncryption(serverPolicy, file.server_encryption)
    );

    const [name, setName] = useState(file.name);
    const opened = useOpenedFile(file.e2e ? file : null);
    const unlock = useUnlockPrompt();
    const openFile = opened.status === 'open' ? opened : null;
    const [e2eName, setE2EName] = useState<string | null>(null);
    const [expiry, setExpiry] = useState(KEEP);
    const [custom, setCustom] = useState<DateTimeValue>(EMPTY_DATE_TIME);
    const [downloads, setDownloads] = useState(KEEP);
    const [count, setCount] = useState('');
    const [passwordAction, setPasswordAction] = useState<PasswordAction>('keep');
    const [password, setPassword] = useState('');
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState<unknown>(null);
    const [confirm, setConfirm] = useState<
        'discard' | 'hotlink' | 'regenerate' | 'deleteHotlink' | 'move' | 'replace' | null
    >(null);
    const e2ePolicy = e2eCryptoAvailable() ? config.encryption.e2e : 'unavailable';
    const [replaceE2EChoice, setReplaceE2E] = useState(file.e2e);
    const replaceE2E = e2ePolicy === 'required' || (e2ePolicy === 'optional' && replaceE2EChoice);
    const myKey = useMyKey();
    const [replacing, setReplacing] = useState<File | null>(null);
    const [onceAsk, setOnceAsk] = useState<((ok: boolean) => void) | null>(null);
    const [dialog, setDialog] = useState<'share' | 'duplicate' | 'transfer' | 'replace' | null>(null);
    const [hotlinkBusy, setHotlinkBusy] = useState(false);

    const customAt = expiry === 'custom' ? readDateTime(custom, me.timezone) : null;
    const problem = customAt instanceof Date ? expiryDateProblem(customAt, policy, now) : null;
    const expiryChoice = expiryFromCode(expiry);
    const downloadsChoice = downloadsFromCode(downloads, count);
    const nameChanged = !file.e2e && name.trim() !== file.name && name.trim() !== '';
    const e2eRenamed =
        openFile !== null && e2eName !== null && e2eName.trim() !== '' && e2eName.trim() !== openFile.meta.name;
    const dirty = nameChanged || e2eRenamed || expiry !== KEEP || downloads !== KEEP || passwordAction !== 'keep';
    const expiryOk =
        expiry === KEEP ||
        (expiryChoice !== null && (expiry !== 'custom' || (customAt instanceof Date && problem === null)));
    const downloadsOk =
        downloads === KEEP ||
        (downloadsChoice !== null &&
            (downloadsChoice.kind === 'unlimited' || validDownloadCount(downloadsChoice.count, policy)));
    const passwordOk = passwordAction !== 'set' || password !== '';
    const valid =
        expiryOk &&
        downloadsOk &&
        passwordOk &&
        (file.e2e ? e2eName === null || e2eName.trim() !== '' : name.trim() !== '');

    const patch = (): FileUpdate => {
        const body: FileUpdate = {};
        if (nameChanged) {
            body.name = name.trim();
        }
        if (expiryChoice?.kind === 'seconds') {
            body.expires_in = expiryChoice.seconds;
        } else if (expiryChoice?.kind === 'none') {
            body.expires_at = null;
        } else if (expiryChoice?.kind === 'custom' && customAt instanceof Date) {
            body.expires_at = utcTime(customAt);
        }
        if (downloads !== KEEP && downloadsChoice !== null) {
            body.downloads_remaining = downloadsChoice.kind === 'count' ? downloadsChoice.count : null;
        }
        if (passwordAction === 'set') {
            body.password = password;
        } else if (passwordAction === 'remove') {
            body.password = null;
        }
        return body;
    };

    // A change that the hotlink of the file would not survive.
    const losesHotlink = () => {
        if (file.hotlink_url === null) {
            return false;
        }
        const next = {
            ...file,
            name: nameChanged ? name.trim() : file.name,
            has_password: passwordAction === 'set' ? true : passwordAction === 'remove' ? false : file.has_password,
            downloads_remaining:
                downloads !== KEEP && downloadsChoice !== null
                    ? downloadsChoice.kind === 'count'
                        ? downloadsChoice.count
                        : null
                    : file.downloads_remaining,
        };
        return hotlinkCause(next) !== null;
    };

    const save = async () => {
        setBusy(true);
        setError(null);
        try {
            const body = patch();
            if (e2eRenamed && e2eName !== null) {
                body.e2e_meta = await renamedMeta(openFile, e2eName.trim());
            }
            await api<FileItem>(`/files/${file.id}`, { method: 'PATCH', body, ifMatch: etag });
            invalidate('files');
            toast.success(t('common.saved'));
        } catch (e) {
            setError(e);
        } finally {
            setBusy(false);
        }
    };

    const submit = () => {
        if (!dirty) {
            toast.success(t('common.noChanges'));
            return;
        }
        if (!valid) {
            return;
        }
        if (losesHotlink()) {
            setConfirm('hotlink');
            return;
        }
        void save();
    };

    const requestClose = () => {
        if (dirty) {
            setConfirm('discard');
        } else {
            onClose();
        }
    };

    // Uploads f as the new content, encrypted end to end for the owner of the file when chosen.
    const startReplace = async (f: File) => {
        const fields = { replace_file_id: file.id, ...serverEncryptionFields(serverPolicy, replaceServer) };
        if (!replaceE2E) {
            uploadQueue.add([f], fields);
        } else {
            let target: UploadTarget;
            try {
                target = await resolveUploadTarget({
                    me,
                    destination:
                        file.owner_group !== null ? { kind: 'group', groupId: file.owner_group.id } : { kind: 'mine' },
                    hasUserKey: myKey.data !== null && myKey.data !== undefined,
                    askUnlock: () => unlock.ask(t('upload.e2eUnlock')),
                    confirmOnce: () => new Promise<boolean>(resolve => setOnceAsk(() => resolve)),
                });
            } catch (e) {
                setError(e);
                return;
            }
            if (target.kind === 'cancel') {
                return;
            }
            const owner = target.kind === 'envelope' ? target.target : null;
            uploadQueue.add([f], fields, next => prepareE2EUpload(next, owner));
        }
        setQueuePanelOpen(true);
        toast.success(t('replace.started', { name: f.name }));
    };

    const run = async (fn: () => Promise<unknown>, done: string) => {
        setHotlinkBusy(true);
        setError(null);
        try {
            await fn();
            invalidate('files');
            toast.success(done);
        } catch (e) {
            setError(e);
        } finally {
            setHotlinkBusy(false);
        }
    };

    const status = fileStatus(file, now);
    const purge = purgeAt(file, now);
    const cause = hotlinkCause(file);
    const hotlinksOn = config.features.hotlinks;
    const rights = fileRights(me, file);
    const targets = transferTargets(me, file, groups);
    const canTransfer = targets.me || targets.groups.length > 0 || targets.user;
    const maxDays = Math.floor(maxExpirySeconds(policy) / DAY_SECONDS);

    return (
        <>
            <Dialog
                open={confirm === null && dialog === null && onceAsk === null}
                wide
                title={
                    <span dir='auto' className='break-all'>
                        <FileNameText file={file} />
                    </span>
                }
                onClose={requestClose}
                onSubmit={e => {
                    e.preventDefault();
                    submit();
                }}
                footer={
                    rights.manage ? (
                        <>
                            <Button
                                variant='danger'
                                className='mr-auto'
                                icon='delete'
                                onClick={() => {
                                    void actions.remove([file]).then(out => {
                                        if (out.ok.length > 0) {
                                            onClose();
                                        }
                                    });
                                }}
                            >
                                {t('common.delete')}
                            </Button>
                            <Button onClick={requestClose}>{t('common.cancel')}</Button>
                            <Button variant='primary' type='submit' busy={busy} disabled={dirty && !valid}>
                                {t('common.save')}
                            </Button>
                        </>
                    ) : (
                        <Button onClick={onClose}>{t('common.close')}</Button>
                    )
                }
            >
                {status !== 'active' && (
                    <InlineAlert tone='warning'>
                        {t(`detail.inactive.${status}`)}{' '}
                        {purge !== null && (
                            <>
                                {t('files.purgeAt')} <DetailTime value={purge} timeZone={me.timezone} />
                            </>
                        )}
                    </InlineAlert>
                )}
                {file.type_category === 'image' && !file.e2e && (
                    <img
                        src={apiURL(`/files/${file.id}/preview`)}
                        alt={t('detail.preview', { name: file.name })}
                        className='mx-auto max-h-64 rounded border border-line object-contain'
                    />
                )}

                {file.e2e && (
                    <Part title={t('detail.sections.e2e')}>
                        <E2EFilePanel
                            file={file}
                            opened={opened}
                            blobMax={config.encryption.e2e_blob_max_bytes}
                            canDownload={rights.download}
                            onUnlock={() => void unlock.ask()}
                        />
                        {openFile !== null && rights.manage && (
                            <TextField
                                label={t('detail.name')}
                                value={e2eName ?? openFile.meta.name}
                                maxLength={255}
                                dir='auto'
                                onChange={e => setE2EName(e.currentTarget.value)}
                                error={e2eName !== null && e2eName.trim() === '' ? t('detail.nameRequired') : null}
                            />
                        )}
                    </Part>
                )}

                <Part title={t('detail.sections.share')}>
                    {file.share_url !== null &&
                        (!file.e2e ? (
                            <CopyField label={t('share.kind.page')} value={file.share_url} />
                        ) : (
                            openFile !== null && (
                                <CopyField
                                    label={t('share.kind.page')}
                                    value={linkWithKey(file.share_url, encodeLinkKey(openFile.key))}
                                />
                            )
                        ))}
                    {file.e2e && openFile === null && <p className='text-sm text-muted'>{t('e2e.file.noLink')}</p>}
                    <div className='flex flex-wrap gap-2'>
                        {!file.received && (!file.e2e || openFile !== null) && (
                            <Button icon='share' onClick={() => setDialog('share')}>
                                {t('files.share')}
                            </Button>
                        )}
                        {rights.download && !file.e2e && (
                            <a href={apiURL(`/files/${file.id}/content`)} className={buttonClass('secondary')}>
                                {t('files.download')}
                            </a>
                        )}
                        {rights.manage && (
                            <Button icon='autorenew' onClick={() => setConfirm('regenerate')}>
                                {t('detail.regenerate')}
                            </Button>
                        )}
                    </div>
                </Part>

                <Part title={t('detail.sections.limits')}>
                    {!file.e2e && rights.manage && (
                        <TextField
                            label={t('detail.name')}
                            value={name}
                            maxLength={510}
                            dir='auto'
                            onChange={e => setName(e.currentTarget.value)}
                            error={name.trim() === '' ? t('detail.nameRequired') : null}
                        />
                    )}
                    <dl className='grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-1 text-sm'>
                        <Info label={t('files.columns.expiry')}>
                            <ExpiryText file={file} now={now} />
                        </Info>
                        <Info label={t('files.columns.downloads')}>
                            <DownloadsText file={file} />
                        </Info>
                    </dl>
                    {rights.manage && (
                        <>
                            <div className='grid gap-4 md:grid-cols-2'>
                                <ExpiryField
                                    policy={policy}
                                    code={expiry}
                                    onCode={setExpiry}
                                    custom={custom}
                                    onCustom={setCustom}
                                    timeZone={me.timezone}
                                    required={false}
                                    extra={[{ value: KEEP, label: t('detail.keep') }]}
                                    error={
                                        problem === 'tooSoon'
                                            ? t('limits.tooSoon')
                                            : problem === 'tooLate'
                                              ? t('limits.tooLate', { count: maxDays })
                                              : null
                                    }
                                />
                                <DownloadsField
                                    policy={policy}
                                    code={downloads}
                                    onCode={setDownloads}
                                    count={count}
                                    onCount={setCount}
                                    required={false}
                                    extra={[{ value: KEEP, label: t('detail.keep') }]}
                                    error={
                                        downloads === 'custom' && count !== '' && downloadsChoice === null
                                            ? t('limits.countInvalid')
                                            : null
                                    }
                                />
                            </div>
                            <RadioGroup<PasswordAction>
                                legend={t('limits.password')}
                                name='password-action'
                                inline
                                value={passwordAction}
                                onChange={setPasswordAction}
                                options={[
                                    {
                                        value: 'keep',
                                        label: file.has_password ? t('detail.passwordKeep') : t('detail.passwordNone'),
                                    },
                                    {
                                        value: 'set',
                                        label: file.has_password ? t('detail.passwordChange') : t('detail.passwordSet'),
                                    },
                                    ...(file.has_password
                                        ? [{ value: 'remove' as const, label: t('detail.passwordRemove') }]
                                        : []),
                                ]}
                            />
                            {passwordAction === 'set' && (
                                <TextField
                                    label={t('detail.newPassword')}
                                    type='password'
                                    autoComplete='new-password'
                                    value={password}
                                    onChange={e => setPassword(e.currentTarget.value)}
                                />
                            )}
                        </>
                    )}
                </Part>

                <Part title={t('detail.sections.hotlink')}>
                    {!hotlinksOn && <p className='text-sm text-muted'>{t('hotlink.disabled')}</p>}
                    {file.hotlink_url !== null ? (
                        <>
                            <CopyField label={t('share.kind.hotlink')} value={file.hotlink_url} />
                            {rights.manage && (
                                <div className='flex flex-wrap gap-2'>
                                    <Button
                                        icon='autorenew'
                                        busy={hotlinkBusy}
                                        onClick={() =>
                                            void run(
                                                () =>
                                                    api(`/files/${file.id}/regenerate-links`, {
                                                        method: 'POST',
                                                        body: { share: false, hotlink: true },
                                                    }),
                                                t('hotlink.regenerated')
                                            )
                                        }
                                    >
                                        {t('hotlink.regenerate')}
                                    </Button>
                                    <Button
                                        variant='danger'
                                        icon='link_off'
                                        onClick={() => setConfirm('deleteHotlink')}
                                    >
                                        {t('hotlink.delete')}
                                    </Button>
                                </div>
                            )}
                        </>
                    ) : !rights.manage ? null : cause === null ? (
                        hotlinksOn && (
                            <Button
                                icon='add_link'
                                busy={hotlinkBusy}
                                onClick={() =>
                                    void run(
                                        () => api<Hotlink>(`/files/${file.id}/hotlink`, { method: 'POST' }),
                                        t('hotlink.created')
                                    )
                                }
                            >
                                {t('share.createHotlink')}
                            </Button>
                        )
                    ) : (
                        <p className='text-sm text-muted'>{t(`hotlink.cause.${cause}`)}</p>
                    )}
                    <p className='text-xs text-muted'>{t('hotlink.description')}</p>
                </Part>

                {rights.manage && !file.received && (
                    <Part title={t('detail.sections.replace')}>
                        <p className='text-sm text-muted'>{t('replace.keeps')}</p>
                        <ServerEncryptionField
                            policy={serverPolicy}
                            checked={replaceServer}
                            onChange={setReplaceServer}
                        />
                        <E2EField policy={e2ePolicy} checked={replaceE2E} onChange={setReplaceE2E} />
                        <div className='flex flex-wrap gap-2'>
                            <Button icon='upload_file' onClick={() => replaceInput.current?.click()}>
                                {t('replace.upload')}
                            </Button>
                            <Button icon='swap_horiz' onClick={() => setDialog('replace')}>
                                {t('replace.fromFile')}
                            </Button>
                        </div>
                        <input
                            ref={replaceInput}
                            type='file'
                            hidden
                            data-testid='replace-input'
                            onChange={e => {
                                const f = e.currentTarget.files?.[0];
                                e.currentTarget.value = '';
                                if (f === undefined) {
                                    return;
                                }
                                if (replaceE2E || file.e2e) {
                                    setReplacing(f);
                                    setConfirm('replace');
                                } else {
                                    void startReplace(f);
                                }
                            }}
                        />
                    </Part>
                )}

                <Part title={t('detail.sections.info')}>
                    <dl className='grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-1 text-sm'>
                        <Info label={t('files.columns.size')}>{formatBytes(file.size, lang)}</Info>
                        <Info label={t('detail.type')}>
                            {t(`files.types.${file.type_category}`)}{' '}
                            <span className='text-xs text-muted'>({file.content_type})</span>
                        </Info>
                        <Info label={t('files.columns.uploaded')}>
                            <DetailTime value={file.created_at} timeZone={me.timezone} />
                        </Info>
                        <Info label={t('detail.updated')}>
                            <DetailTime value={file.updated_at} timeZone={me.timezone} />
                        </Info>
                        <Info label={t('files.columns.uploadedBy')}>
                            <UserRefLabel user={file.uploaded_by_user} />
                        </Info>
                        <Info label={t('detail.downloadCount')}>{file.download_count}</Info>
                        <Info label={t('filters.encryption')}>{t(`filters.encryptions.${fileEncryption(file)}`)}</Info>
                    </dl>
                </Part>

                <Part title={t('detail.sections.owner')}>
                    <dl className='grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-1 text-sm'>
                        <Info label={t('files.columns.owner')}>
                            <OwnerLabel file={file} />
                        </Info>
                        {file.owner_kind === 'shared' && (
                            <Info label={t('detail.sharedBy')}>
                                <UserRefLabel user={file.shared_by_user} />
                            </Info>
                        )}
                    </dl>
                    {file.owner_kind === 'shared' && (
                        <p className='text-xs text-muted'>{t('owner.sharedDescription')}</p>
                    )}
                    <div className='flex flex-wrap gap-2'>
                        {canTransfer && (
                            <Button icon='manage_accounts' onClick={() => setDialog('transfer')}>
                                {t('transfer.title')}
                            </Button>
                        )}
                        {rights.moveToShared && (
                            <Button icon='workspaces' onClick={() => setConfirm('move')}>
                                {t('files.bulk.moveToShared')}
                            </Button>
                        )}
                        {rights.duplicate && (
                            <Button icon='file_copy' onClick={() => setDialog('duplicate')}>
                                {t('files.duplicate')}
                            </Button>
                        )}
                    </div>
                </Part>

                {error !== null && (
                    <InlineAlert tone='danger' live>
                        {errorMessage(t, error)}
                    </InlineAlert>
                )}
            </Dialog>

            <ConfirmDialog
                open={confirm === 'discard'}
                title={t('detail.discardTitle')}
                confirmLabel={t('detail.discard')}
                danger
                onClose={() => setConfirm(null)}
                onConfirm={async () => onClose()}
            >
                {t('detail.discardBody')}
            </ConfirmDialog>
            <ConfirmDialog
                open={confirm === 'hotlink'}
                title={t('detail.hotlinkLossTitle')}
                confirmLabel={t('common.save')}
                danger
                onClose={() => setConfirm(null)}
                onConfirm={save}
            >
                {t('detail.hotlinkLossBody')}
            </ConfirmDialog>
            <ConfirmDialog
                open={confirm === 'regenerate'}
                title={t('detail.regenerateTitle')}
                confirmLabel={t('detail.regenerate')}
                danger
                onClose={() => setConfirm(null)}
                onConfirm={async () => {
                    await api(`/files/${file.id}/regenerate-links`, { method: 'POST', body: { share: true } });
                    invalidate('files');
                    toast.success(t('detail.regenerated'));
                }}
            >
                {t('detail.regenerateBody')}
            </ConfirmDialog>
            <ConfirmDialog
                open={confirm === 'deleteHotlink'}
                title={t('hotlink.deleteTitle')}
                confirmLabel={t('hotlink.delete')}
                danger
                onClose={() => setConfirm(null)}
                onConfirm={async () => {
                    await api(`/files/${file.id}/hotlink`, { method: 'DELETE' });
                    invalidate('files');
                    toast.success(t('hotlink.deleted'));
                }}
            >
                {t('hotlink.deleteBody')}
            </ConfirmDialog>
            <ConfirmDialog
                open={confirm === 'move'}
                title={t('files.bulk.moveToShared')}
                confirmLabel={t('files.bulk.moveToShared')}
                onClose={() => setConfirm(null)}
                onConfirm={async () => {
                    await api(`/files/${file.id}/move-to-shared`, { method: 'POST' });
                    invalidate('files');
                    invalidate('me');
                    toast.success(t('files.movedToShared', { count: 1 }));
                }}
            >
                {t('detail.moveBody')} {t('owner.sharedDescription')}
            </ConfirmDialog>
            <ConfirmDialog
                open={confirm === 'replace'}
                title={t('detail.sections.replace')}
                confirmLabel={t('replace.upload')}
                onClose={() => {
                    setConfirm(null);
                    setReplacing(null);
                }}
                onConfirm={async () => {
                    if (replacing !== null) {
                        void startReplace(replacing);
                    }
                }}
            >
                {replaceE2E ? t('replace.e2eNewKey') : t('replace.e2eToPlain')}
            </ConfirmDialog>
            <ConfirmDialog
                open={onceAsk !== null}
                title={t('upload.e2eNoGroupKeyTitle')}
                confirmLabel={t('replace.upload')}
                onClose={() => {
                    onceAsk?.(false);
                    setOnceAsk(null);
                }}
                onConfirm={async () => {
                    onceAsk?.(true);
                    setOnceAsk(null);
                }}
            >
                {t('upload.e2eNoGroupKey')}
            </ConfirmDialog>
            {unlock.dialog}
            {dialog === 'share' && (
                <ShareDialog
                    file={file}
                    e2e={
                        openFile === null
                            ? undefined
                            : { name: openFile.meta.name, linkKey: encodeLinkKey(openFile.key), once: false }
                    }
                    onClose={() => setDialog(null)}
                />
            )}
            {dialog === 'duplicate' && <DuplicateDialog file={file} onClose={() => setDialog(null)} />}
            {dialog === 'transfer' && (
                <TransferDialog
                    file={file}
                    e2e={file.e2e ? file : undefined}
                    onClose={() => setDialog(null)}
                    onDone={() => setDialog(null)}
                />
            )}
            {dialog === 'replace' && (
                <ReplaceFromFileDialog file={file} onClose={() => setDialog(null)} onDone={() => setDialog(null)} />
            )}
        </>
    );
}
