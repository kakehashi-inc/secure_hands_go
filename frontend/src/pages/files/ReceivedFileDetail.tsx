import { useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { apiURL } from '../../api/client';
import { useFileRequest } from '../../api/requests';
import { useSystemConfig } from '../../api/system';
import type { FileItem } from '../../api/types';
import { Button, buttonClass } from '../../components/Button';
import { Dialog } from '../../components/Dialog';
import { E2EFilePanel } from '../../components/E2EFilePanel';
import { useUnlockPrompt } from '../../components/E2EUnlockDialog';
import { FileNameText } from '../../components/FileNameText';
import { Icon } from '../../components/Icon';
import { InlineAlert } from '../../components/InlineAlert';
import { OwnerLabel } from '../../components/OwnerLabel';
import { CommentText, ReceivedBadge, ReceivedLinkLabel } from '../../components/ReceivedFileList';
import { DetailTime } from '../../components/TimeText';
import { useOpenedFile } from '../../e2e/openedFile';
import { formatBytes, formatNumber } from '../../i18n/format';
import { fileRights, transferTargets } from '../../lib/fileRights';
import { fileEncryption } from '../../lib/fileState';
import { requestRights } from '../../lib/requestRights';
import { isAdmin, useMe } from '../../session/session';
import { DuplicateDialog, TransferDialog } from './FileDialogs';
import { useFileActions } from './fileActions';
import { useGroupOptions } from './UploadPanel';

function Info({ label, children }: { label: string; children: ReactNode }) {
    return (
        <>
            <dt className='text-muted'>{label}</dt>
            <dd className='min-w-0 break-words'>{children}</dd>
        </>
    );
}

/**
 * The detail of a received file: the caution about its content, the
 * download, the link it came through and its comment, the facts of the
 * file and, for a file without a link, its owner. It offers the duplicate,
 * the change of owner and the deletion that the user may do.
 */
export function ReceivedFileDetail({ file, onClose }: { file: FileItem; onClose: () => void }) {
    const { t, i18n } = useTranslation();
    const me = useMe();
    const actions = useFileActions();
    const { groups } = useGroupOptions(me);
    const [dialog, setDialog] = useState<'duplicate' | 'transfer' | null>(null);
    const linkId = file.file_request_id;
    const link = useFileRequest(linkId).data?.data;
    const rights = fileRights(me, file);
    const duplicate =
        !file.e2e &&
        (linkId === null ? rights.duplicate : isAdmin(me) || (link !== undefined && requestRights(me, link).duplicate));
    const targets = transferTargets(me, file, groups);
    const canTransfer = targets.me || targets.groups.length > 0 || targets.user;
    const lang = i18n.language;
    const config = useSystemConfig();
    const opened = useOpenedFile(file.e2e ? file : null);
    const unlock = useUnlockPrompt();
    const comment = file.e2e ? (opened.status === 'open' ? opened.comment : null) : file.comment;

    return (
        <>
            <Dialog
                open
                wide
                title={
                    <span className='break-all' dir='auto'>
                        <FileNameText file={file} />
                    </span>
                }
                onClose={onClose}
                footer={
                    <>
                        {rights.manage && (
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
                        )}
                        <Button onClick={onClose}>{t('common.close')}</Button>
                    </>
                }
            >
                <div className='flex flex-wrap gap-1'>
                    <ReceivedBadge />
                </div>
                <InlineAlert tone='warning'>{t('received.caution')}</InlineAlert>
                {file.e2e && (
                    <E2EFilePanel
                        file={file}
                        opened={opened}
                        blobMax={config.data?.encryption.e2e_blob_max_bytes}
                        canDownload={rights.download}
                        onUnlock={() => void unlock.ask()}
                    />
                )}
                <div className='flex flex-wrap gap-2'>
                    {rights.download && !file.e2e && (
                        <a href={apiURL(`/files/${file.id}/content`)} className={buttonClass('primary')}>
                            <Icon name='download' className='text-lg' />
                            {t('files.download')}
                        </a>
                    )}
                    {duplicate && (
                        <Button icon='file_copy' onClick={() => setDialog('duplicate')}>
                            {t('files.duplicate')}
                        </Button>
                    )}
                    {canTransfer && (
                        <Button icon='manage_accounts' onClick={() => setDialog('transfer')}>
                            {t('transfer.title')}
                        </Button>
                    )}
                </div>
                <dl className='grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-2 text-sm'>
                    <Info label={t('received.columns.link')}>
                        <ReceivedLinkLabel file={file} />
                    </Info>
                    <Info label={t('received.columns.comment')}>
                        {comment === null ? (
                            file.e2e &&
                            file.e2e_comment !== null && (
                                <span className='text-muted'>{t('e2e.file.encryptedComment')}</span>
                            )
                        ) : comment === '' ? (
                            <span className='text-muted'>{t('received.noComment')}</span>
                        ) : (
                            <CommentText comment={comment} />
                        )}
                    </Info>
                    <Info label={t('files.columns.size')}>{formatBytes(file.size, lang)}</Info>
                    <Info label={t('detail.type')}>
                        {t(`files.types.${file.type_category}`)}{' '}
                        <span className='text-xs text-muted'>({file.content_type})</span>
                    </Info>
                    <Info label={t('received.columns.received')}>
                        <DetailTime value={file.created_at} timeZone={me.timezone} />
                    </Info>
                    <Info label={t('detail.downloadCount')}>{formatNumber(file.download_count, lang)}</Info>
                    <Info label={t('filters.encryption')}>{t(`filters.encryptions.${fileEncryption(file)}`)}</Info>
                    {linkId === null && (
                        <Info label={t('files.columns.owner')}>
                            <OwnerLabel file={file} />
                        </Info>
                    )}
                </dl>
            </Dialog>
            {unlock.dialog}
            {dialog === 'duplicate' && <DuplicateDialog file={file} onClose={() => setDialog(null)} />}
            {dialog === 'transfer' && (
                <TransferDialog
                    file={file}
                    e2e={file.e2e ? file : undefined}
                    onClose={() => setDialog(null)}
                    onDone={() => setDialog(null)}
                />
            )}
        </>
    );
}
