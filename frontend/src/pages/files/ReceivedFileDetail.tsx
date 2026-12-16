import { useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { apiURL } from '../../api/client';
import { useFileRequest } from '../../api/requests';
import type { FileItem } from '../../api/types';
import { Button, buttonClass } from '../../components/Button';
import { Dialog } from '../../components/Dialog';
import { Icon } from '../../components/Icon';
import { InlineAlert } from '../../components/InlineAlert';
import { OwnerLabel } from '../../components/OwnerLabel';
import { CommentText, ReceivedBadge, ReceivedLinkLabel } from '../../components/ReceivedFileList';
import { DetailTime } from '../../components/TimeText';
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
    const name = file.e2e && file.name === '' ? t('files.encryptedName') : file.name;

    return (
        <>
            <Dialog
                open
                wide
                title={
                    <span className='break-all' dir='auto'>
                        {name}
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
                <div className='flex flex-wrap gap-2'>
                    {rights.download && (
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
                        {file.comment === null ? null : file.comment === '' ? (
                            <span className='text-muted'>{t('received.noComment')}</span>
                        ) : (
                            <CommentText comment={file.comment} />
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
            {dialog === 'duplicate' && <DuplicateDialog file={file} onClose={() => setDialog(null)} />}
            {dialog === 'transfer' && (
                <TransferDialog file={file} onClose={() => setDialog(null)} onDone={() => setDialog(null)} />
            )}
        </>
    );
}
