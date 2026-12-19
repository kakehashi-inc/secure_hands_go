import { useId, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useLocation, useNavigate, useParams } from 'react-router';
import { api, apiFetch, apiURL, type ApiResponse } from '../../api/client';
import { invalidate, useQuery } from '../../api/query';
import { useSystemConfig } from '../../api/system';
import type { FileItem, FileUpdate, SystemConfig } from '../../api/types';
import { Button, buttonClass } from '../../components/Button';
import { ConfirmDialog } from '../../components/ConfirmDialog';
import { CopyInput } from '../../components/CopyField';
import { CountLimit } from '../../components/CountLimit';
import { Dialog } from '../../components/Dialog';
import { Disclosure } from '../../components/Disclosure';
import { E2EFilePanel } from '../../components/E2EFilePanel';
import { useUnlockPrompt } from '../../components/E2EUnlockDialog';
import { ExpiryLimit } from '../../components/ExpiryLimit';
import { FieldRow } from '../../components/FieldRow';
import { FileNameText } from '../../components/FileNameText';
import { FormRows } from '../../components/FormRows';
import { Icon } from '../../components/Icon';
import { Info, InfoList } from '../../components/InfoList';
import { InlineAlert } from '../../components/InlineAlert';
import { LoadError, Skeleton } from '../../components/Loading';
import { OwnerLabel, UserRefLabel } from '../../components/OwnerLabel';
import { PasswordLimit } from '../../components/PasswordLimit';
import { ShareDialog } from '../../components/ShareDialog';
import { INPUT } from '../../components/styles';
import { DetailTime, ListTime } from '../../components/TimeText';
import { useToast } from '../../components/Toast';
import { encodeLinkKey } from '../../crypto/envelope';
import { linkWithKey } from '../../e2e/linkKey';
import { renamedMeta, useOpenedFile } from '../../e2e/openedFile';
import { useNow } from '../../hooks/useNow';
import { errorMessage } from '../../lib/errors';
import { fileRights, transferTargets } from '../../lib/fileRights';
import { fileStatus, hotlinkCause, purgeAt } from '../../lib/fileState';
import {
    countInputOf,
    expiryChange,
    expiryInputAt,
    readExpiry,
    sameCount,
    sameExpiry,
    wholeNumber,
} from '../../lib/limitInput';
import { passwordProblem } from '../../lib/linkPassword';
import { maxDownloads, startDownloads } from '../../lib/uploadSettings';
import { useMe } from '../../session/session';
import { DuplicateDialog } from './DuplicateDialog';
import { useFileActions } from './fileActions';
import { FileFacts } from './FileFacts';
import { DownloadsText, ExpiryText } from './FileList';
import { HotlinkRow } from './HotlinkRow';
import { ReceivedFileDetail } from './ReceivedFileDetail';
import { ReplaceDialog } from './ReplaceDialog';
import { TransferDialog } from './TransferDialog';
import { useGroupOptions } from './UploadPanel';

/**
 * /files/:fileId: the detail of a file over the list, or the detail of a
 * received file. The link comes first, then the name and the limits with
 * their values in force beside the facts of the file, and the operations
 * that are rarely used are folded. Only what the user may do with the file
 * is offered. Changes are saved with "Save" only; closing with unsaved
 * changes asks first.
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
    // The file whose rarely used operations are unfolded; they stay so when the file is read again.
    const [unfolded, setUnfolded] = useState<number | null>(null);
    const close = () => navigate({ pathname: '/files', search });
    if (data === undefined || config.data === undefined) {
        return (
            <Dialog open size='xl' title={t('detail.title')} onClose={close}>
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
            unfolded={unfolded === id}
            onUnfold={open => setUnfolded(open ? id : null)}
            onClose={close}
        />
    );
}

type Confirm = 'discard' | 'hotlink' | 'regenerate' | 'deleteHotlink' | 'move';

function DetailForm({
    file,
    etag,
    config,
    unfolded,
    onUnfold,
    onClose,
}: {
    file: FileItem;
    etag: string | null;
    config: SystemConfig;
    /** Whether the operations that are rarely used are unfolded. */
    unfolded: boolean;
    onUnfold: (open: boolean) => void;
    onClose: () => void;
}) {
    const { t } = useTranslation();
    const me = useMe();
    const toast = useToast();
    const now = useNow();
    const actions = useFileActions();
    const { groups } = useGroupOptions(me);
    const policy = config.limits;
    const nameId = useId();
    const linkId = useId();

    const opened = useOpenedFile(file.e2e ? file : null);
    const unlock = useUnlockPrompt();
    const openFile = opened.status === 'open' ? opened : null;
    // null is the name as it is.
    const [typedName, setTypedName] = useState<string | null>(null);
    const [startExpiry] = useState(() => expiryInputAt(file.expires_at, policy, me.timezone));
    const [startCount] = useState(() => countInputOf(file.downloads_remaining, startDownloads(policy)));
    const [expiry, setExpiry] = useState(startExpiry);
    const [downloads, setDownloads] = useState(startCount);
    const [password, setPassword] = useState({ on: file.has_password, password: '' });
    const [submitted, setSubmitted] = useState(false);
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState<unknown>(null);
    const [confirm, setConfirm] = useState<Confirm | null>(null);
    const [dialog, setDialog] = useState<'share' | 'duplicate' | 'transfer' | 'replace' | null>(null);

    // The name of an end-to-end file can be read and changed only while the file is open.
    const currentName = file.e2e ? (openFile?.meta.name ?? null) : file.name;
    const name = (typedName ?? currentName ?? '').trim();
    const nameChanged = currentName !== null && name !== currentName;
    const expiryChanged = !sameExpiry(expiry, startExpiry);
    const countChanged = !sameCount(downloads, startCount);
    const passwordChanged = password.on !== file.has_password || (password.on && password.password !== '');
    const dirty = nameChanged || expiryChanged || countChanged || passwordChanged;

    const limit = readExpiry(expiry, policy, me.timezone, now);
    const count = downloads.on ? wholeNumber(downloads.count, 1, maxDownloads(policy)) : null;
    const valid =
        (!nameChanged || name !== '') &&
        (!expiryChanged || typeof limit !== 'string') &&
        (!countChanged || !downloads.on || count !== null) &&
        passwordProblem(password, file.has_password) === null;

    const patch = async (): Promise<FileUpdate> => {
        const body: FileUpdate = {};
        if (nameChanged) {
            if (openFile !== null) {
                body.e2e_meta = await renamedMeta(openFile, name);
            } else {
                body.name = name;
            }
        }
        if (expiryChanged && typeof limit !== 'string') {
            Object.assign(body, expiryChange(limit));
        }
        if (countChanged) {
            body.downloads_remaining = count;
        }
        if (passwordChanged) {
            body.password = password.on ? password.password : null;
        }
        return body;
    };

    // A change that the hotlink of the file would not survive.
    const losesHotlink = () =>
        file.hotlink_url !== null &&
        hotlinkCause({
            ...file,
            name: nameChanged ? name : file.name,
            has_password: password.on,
            downloads_remaining: countChanged ? count : file.downloads_remaining,
        }) !== null;

    const save = async () => {
        setBusy(true);
        setError(null);
        try {
            await api<FileItem>(`/files/${file.id}`, { method: 'PATCH', body: await patch(), ifMatch: etag });
            invalidate('files');
            toast.success(t('common.saved'));
        } catch (e) {
            setError(e);
        } finally {
            setBusy(false);
        }
    };

    const submit = () => {
        setSubmitted(true);
        if (!dirty) {
            toast.success(t('common.noChanges'));
        } else if (valid) {
            if (losesHotlink()) {
                setConfirm('hotlink');
            } else {
                void save();
            }
        }
    };

    const requestClose = () => {
        if (dirty) {
            setConfirm('discard');
        } else {
            onClose();
        }
    };

    const status = fileStatus(file, now);
    const purge = purgeAt(file, now);
    const rights = fileRights(me, file);
    const targets = transferTargets(me, file, groups);
    const canTransfer = targets.me || targets.groups.length > 0 || targets.user;
    const link =
        file.share_url === null || !file.e2e
            ? file.share_url
            : openFile !== null
              ? linkWithKey(file.share_url, encodeLinkKey(openFile.key))
              : null;

    return (
        <>
            <Dialog
                open={confirm === null && dialog === null}
                size='xl'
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
                            <Button variant='primary' type='submit' busy={busy}>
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
                {link !== null && (
                    <div className='space-y-1'>
                        <label htmlFor={linkId} className='block text-base font-medium'>
                            {t('detail.link')}
                        </label>
                        <CopyInput id={linkId} value={link}>
                            <Button icon='share' onClick={() => setDialog('share')}>
                                {t('files.share')}
                            </Button>
                            {rights.download && !file.e2e && (
                                <a href={apiURL(`/files/${file.id}/content`)} className={buttonClass('secondary')}>
                                    <Icon name='download' className='text-xl' />
                                    {t('files.download')}
                                </a>
                            )}
                        </CopyInput>
                    </div>
                )}
                {file.e2e && (
                    <E2EFilePanel
                        file={file}
                        opened={opened}
                        blobMax={config.encryption.e2e_blob_max_bytes}
                        canDownload={rights.download}
                        variant='secondary'
                        onUnlock={() => void unlock.ask()}
                    />
                )}

                <div className='grid gap-x-8 gap-y-6 pt-2 lg:grid-cols-3'>
                    {rights.manage && (
                        <div className='lg:col-span-2'>
                            <FormRows>
                                {currentName !== null && (
                                    <FieldRow label={t('detail.name')} htmlFor={nameId}>
                                        <input
                                            id={nameId}
                                            className={INPUT}
                                            dir='auto'
                                            maxLength={file.e2e ? 255 : 510}
                                            value={typedName ?? currentName}
                                            onChange={e => setTypedName(e.currentTarget.value)}
                                            aria-invalid={name === '' || undefined}
                                            aria-describedby={name === '' ? `${nameId}-err` : undefined}
                                        />
                                        {name === '' && (
                                            <p id={`${nameId}-err`} className='mt-1 text-sm font-medium text-danger'>
                                                {t('detail.nameRequired')}
                                            </p>
                                        )}
                                    </FieldRow>
                                )}
                                <ExpiryLimit
                                    value={expiry}
                                    onChange={setExpiry}
                                    policy={policy}
                                    timeZone={me.timezone}
                                    required={!policy.allow_no_expiry && startExpiry.on}
                                    submitted={submitted}
                                    unchanged={!expiryChanged}
                                />
                                <CountLimit
                                    label={t('filters.remainingCount')}
                                    value={downloads}
                                    onChange={setDownloads}
                                    max={maxDownloads(policy)}
                                    unit={t('limits.unitTimes', { count: Number(downloads.count) })}
                                    required={!policy.allow_unlimited_downloads && startCount.on}
                                    submitted={submitted}
                                    unchanged={!countChanged}
                                />
                                <PasswordLimit
                                    label={t('limits.password')}
                                    value={password}
                                    onChange={setPassword}
                                    submitted={submitted}
                                    kept={file.has_password}
                                />
                            </FormRows>
                        </div>
                    )}
                    <div className={`space-y-4 ${rights.manage ? '' : 'lg:col-span-3'}`}>
                        {file.type_category === 'image' && !file.e2e && (
                            <img
                                src={apiURL(`/files/${file.id}/preview`)}
                                alt={t('detail.preview', { name: file.name })}
                                className='max-h-44 rounded-md object-contain'
                            />
                        )}
                        <InfoList>
                            {!rights.manage && (
                                <>
                                    <Info label={t('files.columns.expiry')}>
                                        <ExpiryText file={file} now={now} />
                                    </Info>
                                    <Info label={t('files.columns.downloads')}>
                                        <DownloadsText file={file} />
                                    </Info>
                                </>
                            )}
                            <FileFacts file={file} opened={opened} />
                            <Info label={t('files.columns.owner')}>
                                <OwnerLabel file={file} />
                            </Info>
                            {file.owner_kind === 'shared' && (
                                <Info label={t('detail.sharedBy')}>
                                    <UserRefLabel user={file.shared_by_user} />
                                </Info>
                            )}
                            <Info label={t('files.columns.uploadedBy')}>
                                <UserRefLabel user={file.uploaded_by_user} />
                            </Info>
                            <Info label={t('files.columns.uploaded')}>
                                <ListTime value={file.created_at} timeZone={me.timezone} />
                            </Info>
                            <Info label={t('detail.updated')}>
                                <ListTime value={file.updated_at} timeZone={me.timezone} />
                            </Info>
                        </InfoList>
                    </div>
                </div>

                {error !== null && (
                    <InlineAlert tone='danger' live>
                        {errorMessage(t, error)}
                    </InlineAlert>
                )}

                {(rights.manage || rights.duplicate || canTransfer || file.hotlink_url !== null) && (
                    <div className='border-t border-line pt-3'>
                        <Disclosure title={t('common.moreActions')} defaultOpen={unfolded} onToggle={onUnfold}>
                            <div className='flex flex-wrap gap-2'>
                                {rights.duplicate && (
                                    <Button icon='file_copy' onClick={() => setDialog('duplicate')}>
                                        {t('files.duplicate')}
                                    </Button>
                                )}
                                {rights.manage && (
                                    <Button icon='swap_horiz' onClick={() => setDialog('replace')}>
                                        {t('replace.title')}
                                    </Button>
                                )}
                                {canTransfer && (
                                    <Button icon='manage_accounts' onClick={() => setDialog('transfer')}>
                                        {t('transfer.title')}
                                    </Button>
                                )}
                                {rights.moveToShared && (
                                    <Button icon='folder_shared' onClick={() => setConfirm('move')}>
                                        {t('files.bulk.moveToShared')}
                                    </Button>
                                )}
                                {rights.manage && (
                                    <Button icon='autorenew' onClick={() => setConfirm('regenerate')}>
                                        {t('detail.regenerate')}
                                    </Button>
                                )}
                            </div>
                            <HotlinkRow
                                file={file}
                                enabled={config.features.hotlinks}
                                canManage={rights.manage}
                                onDelete={() => setConfirm('deleteHotlink')}
                            />
                        </Disclosure>
                    </div>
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
            {dialog === 'replace' && <ReplaceDialog file={file} config={config} onClose={() => setDialog(null)} />}
        </>
    );
}
