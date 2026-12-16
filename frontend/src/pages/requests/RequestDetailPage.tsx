import { useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { Link, Outlet, useLocation, useNavigate, useParams } from 'react-router';
import { isApiError } from '../../api/client';
import { useFileRequest } from '../../api/requests';
import type { FileRequest } from '../../api/types';
import { Button } from '../../components/Button';
import { ConfirmDialog } from '../../components/ConfirmDialog';
import { CopyField } from '../../components/CopyField';
import { Icon } from '../../components/Icon';
import { InlineAlert } from '../../components/InlineAlert';
import { LoadError, Skeleton } from '../../components/Loading';
import { OwnerLabel, UserRefLabel } from '../../components/OwnerLabel';
import { PageHeader, Section } from '../../components/PageHeader';
import { TEXT_LINK } from '../../components/styles';
import { DetailTime } from '../../components/TimeText';
import { useDocumentTitle } from '../../hooks/useDocumentTitle';
import { formatBytes, formatNumber } from '../../i18n/format';
import { transferTargets } from '../../lib/fileRights';
import { requestAsTransferable, requestRights } from '../../lib/requestRights';
import { useMe } from '../../session/session';
import { NotFoundPage } from '../notfound/NotFoundPage';
import { TransferDialog } from '../files/FileDialogs';
import { useGroupOptions } from '../files/UploadPanel';
import { RequestDeleteDialog } from './RequestDeleteDialog';
import { RequestFilesSection } from './RequestFilesSection';
import { RequestKeysSection } from './RequestKeysSection';
import { RequestMembersSection } from './RequestMembersSection';
import { useRequestActions } from './requestActions';
import { RequestExpiry, RequestStatusBadges } from './RequestStatus';

function Info({ label, children }: { label: string; children: ReactNode }) {
    return (
        <>
            <dt className='text-muted'>{label}</dt>
            <dd className='min-w-0 break-words'>{children}</dd>
        </>
    );
}

/**
 * /requests/:requestId: one file request link with its address, settings,
 * received files, members and owner, and the operations the user may do.
 * /requests/:requestId/edit shows the change of the settings over it.
 */
export function RequestDetailPage() {
    const { requestId } = useParams();
    const id = /^[1-9][0-9]*$/.test(requestId ?? '') ? Number(requestId) : null;
    const { data, error, refetch } = useFileRequest(id);
    if (id === null || isApiError(error, 'not_found')) {
        return <NotFoundPage />;
    }
    if (data === undefined) {
        return error !== undefined ? <LoadError error={error} retry={refetch} /> : <Skeleton />;
    }
    return <RequestDetail request={data.data} />;
}

type Pending = 'regenerate' | 'delete' | 'transfer' | 'moveToShared' | null;

function RequestDetail({ request }: { request: FileRequest }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const me = useMe();
    const navigate = useNavigate();
    const { search } = useLocation();
    const actions = useRequestActions();
    const { groups } = useGroupOptions(me);
    const [pending, setPending] = useState<Pending>(null);
    useDocumentTitle(request.title);
    const rights = requestRights(me, request);
    const transferable = requestAsTransferable(request);
    const targets = transferTargets(me, transferable, groups);
    const canTransfer = targets.me || targets.groups.length > 0 || targets.user;
    const shared = request.owner_kind === 'shared';

    return (
        <>
            <p className='mb-2 text-sm'>
                <Link to='/requests' className={TEXT_LINK}>
                    {t('requests.detail.back')}
                </Link>
            </p>
            <PageHeader
                title={<span dir='auto'>{request.title}</span>}
                actions={
                    <>
                        {rights.edit && (
                            <Button icon='edit' onClick={() => navigate({ pathname: 'edit', search })}>
                                {t('requests.detail.edit')}
                            </Button>
                        )}
                        {rights.manage && (
                            <Button variant='danger' icon='delete' onClick={() => setPending('delete')}>
                                {t('common.delete')}
                            </Button>
                        )}
                    </>
                }
            />
            <div className='mb-6 space-y-3'>
                <RequestStatusBadges request={request} />
                {request.status === 'stopped' && (
                    <InlineAlert tone='warning'>{t('requests.detail.stopped')}</InlineAlert>
                )}
                {!request.has_password && <InlineAlert tone='warning'>{t('requests.noPasswordNote')}</InlineAlert>}
            </div>

            <div className='space-y-6'>
                <Section
                    title={t('requests.detail.url')}
                    description={t('requests.detail.urlHelp')}
                    actions={
                        rights.regenerate ? (
                            <Button size='sm' icon='autorenew' onClick={() => setPending('regenerate')}>
                                {t('requests.detail.regenerate')}
                            </Button>
                        ) : undefined
                    }
                >
                    <CopyField label={t('requests.detail.urlLabel')} value={request.url} />
                </Section>

                <Section title={t('requests.detail.settings')}>
                    <dl className='grid grid-cols-1 gap-x-6 gap-y-2 text-sm sm:grid-cols-[max-content_1fr]'>
                        <Info label={t('files.columns.owner')}>
                            <OwnerLabel file={request} />
                        </Info>
                        <Info label={t('requests.detail.createdBy')}>
                            <UserRefLabel user={request.created_by_user} />
                        </Info>
                        {shared && (
                            <Info label={t('requests.detail.sharedBy')}>
                                <UserRefLabel user={request.shared_by_user} />
                            </Info>
                        )}
                        <Info label={t('limits.expiry')}>
                            <RequestExpiry request={request} />
                        </Info>
                        <Info label={t('requests.form.maxFiles')}>
                            {request.max_files === null
                                ? t('limits.unlimited')
                                : t('requests.files', {
                                      count: request.max_files,
                                      value: formatNumber(request.max_files, lang),
                                  })}
                        </Info>
                        <Info label={t('requests.form.maxFileBytes')}>
                            {request.max_file_bytes === null
                                ? t('limits.unlimited')
                                : formatBytes(request.max_file_bytes, lang)}
                        </Info>
                        <Info label={t('requests.columns.received')}>
                            {t('requests.files', {
                                count: request.received_count,
                                value: formatNumber(request.received_count, lang),
                            })}
                        </Info>
                        <Info label={t('requests.form.password')}>
                            {request.has_password ? (
                                <span className='inline-flex items-center gap-1'>
                                    <Icon name='lock' className='text-base text-muted' />
                                    {t('requests.detail.passwordSet')}
                                </span>
                            ) : (
                                <span className='inline-flex items-center gap-1 text-warning'>
                                    <Icon name='lock_open' className='text-base' />
                                    {t('requests.noPassword')}
                                </span>
                            )}
                        </Info>
                        <Info label={t('encryption.server')}>
                            {request.server_encryption ? t('requests.detail.on') : t('requests.detail.off')}
                        </Info>
                        <Info label={t('requests.detail.e2e')}>
                            {request.e2e ? t('requests.detail.on') : t('requests.detail.off')}
                        </Info>
                        <Info label={t('requests.detail.created')}>
                            <DetailTime value={request.created_at} timeZone={me.timezone} />
                        </Info>
                        <Info label={t('requests.detail.updated')}>
                            <DetailTime value={request.updated_at} timeZone={me.timezone} />
                        </Info>
                        <Info label={t('requests.form.note')}>
                            {request.note === '' ? (
                                <span className='text-muted'>{t('requests.detail.noNote')}</span>
                            ) : (
                                <span className='whitespace-pre-wrap' dir='auto'>
                                    {request.note}
                                </span>
                            )}
                        </Info>
                    </dl>
                </Section>

                {rights.files ? (
                    <RequestFilesSection request={request} duplicate={rights.duplicate} />
                ) : (
                    <Section title={t('requests.detail.files')}>
                        <p className='text-sm text-muted'>{t('requests.detail.filesHidden')}</p>
                    </Section>
                )}

                <RequestMembersSection request={request} manage={rights.manage} />

                {request.e2e && rights.files && <RequestKeysSection request={request} manage={rights.manage} />}

                {(canTransfer || rights.moveToShared || rights.returnToMe) && (
                    <Section title={t('requests.detail.owner')} description={t('requests.detail.ownerHelp')}>
                        <div className='flex flex-wrap gap-2'>
                            {canTransfer && (
                                <Button icon='swap_horiz' onClick={() => setPending('transfer')}>
                                    {t('transfer.title')}
                                </Button>
                            )}
                            {rights.moveToShared && (
                                <Button icon='workspaces' onClick={() => setPending('moveToShared')}>
                                    {t('requests.detail.moveToShared')}
                                </Button>
                            )}
                            {rights.returnToMe && (
                                <Button icon='undo' onClick={() => void actions.returnToMe(request, me.id)}>
                                    {t('transfer.returnToMe')}
                                </Button>
                            )}
                        </div>
                    </Section>
                )}
            </div>

            <ConfirmDialog
                open={pending === 'regenerate'}
                title={t('requests.detail.regenerateTitle')}
                confirmLabel={t('requests.detail.regenerate')}
                danger
                onClose={() => setPending(null)}
                onConfirm={() => actions.regenerate(request)}
            >
                {t('requests.detail.regenerateBody')}
            </ConfirmDialog>
            <ConfirmDialog
                open={pending === 'moveToShared'}
                title={
                    <span className='inline-flex items-center gap-2'>
                        <Icon name='workspaces' className='text-xl text-muted' />
                        {t('requests.detail.moveToSharedTitle')}
                    </span>
                }
                confirmLabel={t('requests.detail.moveToShared')}
                onClose={() => setPending(null)}
                onConfirm={() => actions.moveToShared(request)}
            >
                <p>{t('requests.detail.moveToSharedBody')}</p>
                <p className='mt-2 text-muted'>{t('owner.sharedDescription')}</p>
            </ConfirmDialog>
            {pending === 'delete' && (
                <RequestDeleteDialog
                    request={request}
                    onClose={() => setPending(null)}
                    onDeleted={() => navigate({ pathname: '/requests' })}
                />
            )}
            {pending === 'transfer' && (
                <TransferDialog
                    file={{ ...transferable, id: request.id }}
                    path={`/file-requests/${request.id}/transfer`}
                    onClose={() => setPending(null)}
                    onDone={() => setPending(null)}
                />
            )}
            {actions.lossDialog}
            <Outlet />
        </>
    );
}
