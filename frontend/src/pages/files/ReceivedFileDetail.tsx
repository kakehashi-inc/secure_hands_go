import { useState } from 'react';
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
import { Info, InfoList } from '../../components/InfoList';
import { InlineAlert } from '../../components/InlineAlert';
import { OwnerLabel } from '../../components/OwnerLabel';
import { CommentText, ReceivedLinkLabel } from '../../components/ReceivedFileList';
import { DetailTime } from '../../components/TimeText';
import { useOpenedFile } from '../../e2e/openedFile';
import { fileRights, transferTargets } from '../../lib/fileRights';
import { requestRights } from '../../lib/requestRights';
import { isAdmin, useMe } from '../../session/session';
import { DuplicateDialog } from './DuplicateDialog';
import { useFileActions } from './fileActions';
import { FileFacts } from './FileFacts';
import { TransferDialog } from './TransferDialog';
import { useGroupOptions } from './UploadPanel';

/**
 * The detail of a received file: the caution about its content, then the
 * comment and the operations that the user may do beside the facts of the
 * file (the link it came through, or its owner without a link).
 */
export function ReceivedFileDetail({ file, onClose }: { file: FileItem; onClose: () => void }) {
    const { t } = useTranslation();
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
    const config = useSystemConfig();
    const opened = useOpenedFile(file.e2e ? file : null);
    const unlock = useUnlockPrompt();
    const comment = file.e2e ? (opened.status === 'open' ? opened.comment : null) : file.comment;

    return (
        <>
            <Dialog
                open
                size='lg'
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
                <InlineAlert tone='warning'>{t('received.caution')}</InlineAlert>
                <div className='grid gap-x-10 gap-y-6 pt-2 lg:grid-cols-5'>
                    <div className='space-y-5 lg:col-span-3'>
                        <section>
                            <h3 className='mb-1 text-base font-medium'>{t('received.columns.comment')}</h3>
                            {comment === null ? (
                                file.e2e_comment !== null && (
                                    <p className='text-muted'>{t('e2e.file.encryptedComment')}</p>
                                )
                            ) : comment === '' ? (
                                <p className='text-muted'>{t('received.noComment')}</p>
                            ) : (
                                <CommentText comment={comment} />
                            )}
                        </section>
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
                                    <Icon name='download' className='text-xl' />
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
                    </div>
                    <div className='lg:col-span-2'>
                        <InfoList>
                            <Info label={t('received.columns.link')}>
                                <ReceivedLinkLabel file={file} />
                            </Info>
                            {linkId === null && (
                                <Info label={t('files.columns.owner')}>
                                    <OwnerLabel file={file} />
                                </Info>
                            )}
                            <Info label={t('received.columns.received')}>
                                <DetailTime value={file.created_at} timeZone={me.timezone} />
                            </Info>
                            <FileFacts file={file} opened={opened} />
                        </InfoList>
                    </div>
                </div>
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
