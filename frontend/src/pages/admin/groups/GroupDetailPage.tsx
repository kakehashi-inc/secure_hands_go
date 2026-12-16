import { useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { Link, useNavigate, useParams } from 'react-router';
import { api, apiFetch, isApiError, type ApiResponse } from '../../../api/client';
import { invalidate, setQueryData, useQuery } from '../../../api/query';
import type { GroupDetail, GroupMember, GroupMemberPage, Permission } from '../../../api/types';
import { Badge } from '../../../components/Badge';
import { Button } from '../../../components/Button';
import { ConfirmDialog } from '../../../components/ConfirmDialog';
import { useE2ELossConfirm } from '../../../components/E2ELossConfirm';
import { DataList } from '../../../components/DataList';
import { EMAIL_INPUT, TextAreaField, TextField } from '../../../components/Field';
import { InlineAlert } from '../../../components/InlineAlert';
import { LoadError, Skeleton } from '../../../components/Loading';
import { PageHeader, Section } from '../../../components/PageHeader';
import { Pager, useCursorPages } from '../../../components/Pager';
import { PermissionChecks } from '../../../components/PermissionChecks';
import { TEXT_LINK } from '../../../components/styles';
import { useToast } from '../../../components/Toast';
import { UserLabel } from '../../../components/UserLabel';
import { useDocumentTitle } from '../../../hooks/useDocumentTitle';
import { formatBytes, formatListDateTime, formatNumber } from '../../../i18n/format';
import { errorMessage, fieldErrors } from '../../../lib/errors';
import { MAX_GROUP_DESCRIPTION, MAX_GROUP_NAME } from '../../../lib/names';
import { useMe } from '../../../session/session';
import { NotFoundPage } from '../../notfound/NotFoundPage';
import { DeleteOwnerDialog } from '../DeleteOwnerDialog';

/** How many members a page of the list shows. */
const PAGE_SIZE = 50;

/** The query key of the group with id. */
function groupKey(id: number): string {
    return `groups/${id}`;
}

/** The name and the description of a group. */
function ProfileSection({ group, etag }: { group: GroupDetail; etag: string | null }) {
    const { t } = useTranslation();
    const toast = useToast();
    const [name, setName] = useState(group.name);
    const [description, setDescription] = useState(group.description);
    const [errors, setErrors] = useState<Record<string, string | undefined>>({});
    const [error, setError] = useState<string | null>(null);
    const [busy, setBusy] = useState(false);

    const submit = async (e: FormEvent) => {
        e.preventDefault();
        const n = name.trim().length;
        const local = {
            name:
                n === 0
                    ? t('validation.required')
                    : n > MAX_GROUP_NAME
                      ? t('validation.tooLong', { limit: MAX_GROUP_NAME })
                      : undefined,
            description:
                description.trim().length > MAX_GROUP_DESCRIPTION
                    ? t('validation.tooLong', { limit: MAX_GROUP_DESCRIPTION })
                    : undefined,
        };
        setErrors(local);
        if (local.name || local.description) {
            return;
        }
        const patch: { name?: string; description?: string } = {};
        if (name !== group.name) {
            patch.name = name;
        }
        if (description !== group.description) {
            patch.description = description;
        }
        if (Object.keys(patch).length === 0) {
            toast.success(t('common.noChanges'));
            return;
        }
        setBusy(true);
        setError(null);
        try {
            const res = await apiFetch<GroupDetail>(`/groups/${group.id}`, {
                method: 'PATCH',
                body: patch,
                ifMatch: etag,
            });
            setQueryData(groupKey(group.id), res);
            toast.success(t('common.saved'));
        } catch (err) {
            const fields = fieldErrors(t, err);
            if (Object.keys(fields).length > 0) {
                setErrors(fields);
            } else {
                setError(errorMessage(t, err));
            }
        } finally {
            setBusy(false);
        }
    };

    return (
        <Section title={t('groups.profile')}>
            <form noValidate onSubmit={e => void submit(e)} className='space-y-4'>
                <TextField
                    label={t('groups.name')}
                    value={name}
                    onChange={e => setName(e.currentTarget.value)}
                    error={errors.name}
                    description={t('groups.nameHelp')}
                    autoComplete='off'
                />
                <TextAreaField
                    label={t('groups.descriptionLabel')}
                    rows={3}
                    value={description}
                    onChange={e => setDescription(e.currentTarget.value)}
                    error={errors.description}
                />
                {error !== null && (
                    <InlineAlert tone='danger' live>
                        {error}
                    </InlineAlert>
                )}
                <Button type='submit' variant='primary' busy={busy}>
                    {t('common.save')}
                </Button>
            </form>
        </Section>
    );
}

/** The permissions that every member of a group receives. */
function PermissionsSection({ group }: { group: GroupDetail }) {
    const { t } = useTranslation();
    const toast = useToast();
    const [permissions, setPermissions] = useState<Permission[]>(group.permissions);
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState<string | null>(null);
    const save = async () => {
        setBusy(true);
        setError(null);
        try {
            await api(`/groups/${group.id}/permissions`, { method: 'PUT', body: { permissions } });
            invalidate('groups');
            toast.success(t('common.saved'));
        } catch (e) {
            setError(errorMessage(t, e));
        } finally {
            setBusy(false);
        }
    };
    return (
        <Section title={t('groups.permissions')} description={t('groups.permissionsHelp')}>
            <PermissionChecks legend={t('groups.permissionsChoose')} value={permissions} onChange={setPermissions} />
            {error !== null && (
                <InlineAlert tone='danger' live>
                    {error}
                </InlineAlert>
            )}
            <Button
                size='sm'
                variant='primary'
                busy={busy}
                disabled={permissions.join() === group.permissions.join()}
                onClick={() => void save()}
            >
                {t('groups.savePermissions')}
            </Button>
        </Section>
    );
}

/** The members of a group with adding by email address and removing. */
function MembersSection({ group }: { group: GroupDetail }) {
    const { t } = useTranslation();
    const me = useMe();
    const toast = useToast();
    const loss = useE2ELossConfirm();
    const pages = useCursorPages('');
    const key = `${groupKey(group.id)}/members?cursor=${pages.cursor ?? ''}`;
    const { data, error, refetch } = useQuery<GroupMemberPage>(key, () =>
        api<GroupMemberPage>(`/groups/${group.id}/members`, { query: { cursor: pages.cursor, limit: PAGE_SIZE } })
    );
    const [email, setEmail] = useState('');
    const [addError, setAddError] = useState<string | null>(null);
    const [busy, setBusy] = useState(false);
    const [removing, setRemoving] = useState<GroupMember | null>(null);
    const deleted = group.deleted_at !== null;

    const add = async (e: FormEvent) => {
        e.preventDefault();
        if (email.trim() === '') {
            setAddError(t('validation.required'));
            return;
        }
        setBusy(true);
        setAddError(null);
        try {
            const member = await api<GroupMember>(`/groups/${group.id}/members`, { method: 'POST', body: { email } });
            setEmail('');
            invalidate('groups');
            invalidate('users');
            toast.success(t('groups.memberAdded', { name: member.display_name }));
        } catch (err) {
            const fields = fieldErrors(t, err, { email: 'email' });
            setAddError(
                fields.email ?? (isApiError(err, 'not_found') ? t('groups.memberNotFound') : errorMessage(t, err))
            );
        } finally {
            setBusy(false);
        }
    };

    return (
        <Section title={t('groups.members')}>
            {!deleted && (
                <form noValidate onSubmit={e => void add(e)} className='flex flex-wrap items-start gap-2'>
                    <TextField
                        label={t('groups.addMember')}
                        fieldClassName='w-full max-w-sm'
                        {...EMAIL_INPUT}
                        autoComplete='email'
                        value={email}
                        onChange={e => setEmail(e.currentTarget.value)}
                        error={addError}
                    />
                    <Button type='submit' icon='person_add' busy={busy} className='mt-6'>
                        {t('common.add')}
                    </Button>
                </form>
            )}
            {error !== undefined && data === undefined && <LoadError error={error} retry={refetch} />}
            {data === undefined && error === undefined && <Skeleton />}
            {data !== undefined &&
                (data.items.length === 0 ? (
                    <p className='text-sm text-muted'>{t('groups.noMembers')}</p>
                ) : (
                    <>
                        <DataList
                            caption={t('groups.members')}
                            rows={data.items}
                            rowKey={m => m.id}
                            columns={[
                                {
                                    key: 'user',
                                    header: t('users.user'),
                                    cell: m => (
                                        <Link to={`/admin/users/${m.id}`} className={TEXT_LINK}>
                                            <UserLabel
                                                user={{
                                                    id: m.id,
                                                    display_name: m.display_name,
                                                    email: m.email,
                                                    deleted: m.deleted,
                                                }}
                                            />
                                        </Link>
                                    ),
                                },
                                {
                                    key: 'added',
                                    header: t('groups.addedAt'),
                                    cell: m => formatListDateTime(m.added_at, me.timezone),
                                    className: 'whitespace-nowrap',
                                },
                            ]}
                            actionsHeader={<span className='sr-only'>{t('common.actions')}</span>}
                            actions={m =>
                                deleted ? null : (
                                    <Button size='sm' onClick={() => setRemoving(m)}>
                                        {t('groups.removeMember')}
                                    </Button>
                                )
                            }
                        />
                        <Pager pages={pages} nextCursor={data.next_cursor} />
                    </>
                ))}
            <ConfirmDialog
                open={removing !== null}
                title={t('groups.removeTitle', { name: removing?.display_name ?? '' })}
                confirmLabel={t('groups.removeMember')}
                danger
                onClose={() => setRemoving(null)}
                onConfirm={async () => {
                    if (removing !== null) {
                        const done = await loss.run(accept =>
                            api(`/groups/${group.id}/members/${removing.id}`, {
                                method: 'DELETE',
                                query: { accept_e2e_loss: accept || undefined },
                            })
                        );
                        if (!done) {
                            return;
                        }
                        invalidate('groups');
                        invalidate('users');
                        toast.success(t('groups.memberRemoved', { name: removing.display_name }));
                    }
                }}
            >
                {t('groups.removeConfirm')}
            </ConfirmDialog>
            {loss.dialog}
        </Section>
    );
}

/** The things that a group owns and its key for end-to-end encryption. */
function OwnedSection({ group }: { group: GroupDetail }) {
    const { t, i18n } = useTranslation();
    const me = useMe();
    const rows: [string, string][] = [
        [t('groups.memberCount'), formatNumber(group.member_count, i18n.language)],
        [t('groups.files'), formatNumber(group.file_count, i18n.language)],
        [t('groups.totalSize'), formatBytes(group.total_size, i18n.language)],
        [t('groups.requests'), formatNumber(group.request_count, i18n.language)],
        [t('groups.groupKey'), group.e2e_key === null ? t('groups.noGroupKey') : group.e2e_key.fingerprint],
        [t('groups.keyHolders'), formatNumber(group.e2e_key_holders, i18n.language)],
        [t('groups.createdAt'), formatListDateTime(group.created_at, me.timezone)],
    ];
    if (group.deleted_at !== null) {
        rows.unshift([t('groups.deletedAt'), formatListDateTime(group.deleted_at, me.timezone)]);
    }
    return (
        <Section title={t('groups.summary')}>
            <dl className='grid gap-x-6 gap-y-2 text-sm sm:grid-cols-[auto_minmax(0,1fr)]'>
                {rows.map(([k, v]) => (
                    <div key={k} className='contents'>
                        <dt className='text-muted'>{k}</dt>
                        <dd className='break-words'>{v}</dd>
                    </div>
                ))}
            </dl>
        </Section>
    );
}

/** /admin/groups/:groupId: one group with its profile, permissions, members, owned things and deletion. */
export function GroupDetailPage() {
    const { groupId } = useParams();
    const id = /^[1-9][0-9]*$/.test(groupId ?? '') ? Number(groupId) : null;
    const { data, error, refetch } = useQuery<ApiResponse<GroupDetail>>(id === null ? null : groupKey(id), () =>
        apiFetch<GroupDetail>(`/groups/${id}`)
    );
    if (id === null || isApiError(error, 'not_found')) {
        return <NotFoundPage />;
    }
    if (data === undefined) {
        return error !== undefined ? <LoadError error={error} retry={refetch} /> : <Skeleton />;
    }
    return <Group group={data.data} etag={data.etag} />;
}

function Group({ group, etag }: { group: GroupDetail; etag: string | null }) {
    const { t } = useTranslation();
    const toast = useToast();
    const loss = useE2ELossConfirm();
    const navigate = useNavigate();
    const [deleting, setDeleting] = useState(false);
    useDocumentTitle(group.name);
    const deleted = group.deleted_at !== null;
    return (
        <>
            <p className='mb-2 text-sm'>
                <Link to='/admin/groups' className={TEXT_LINK}>
                    {t('groups.backToList')}
                </Link>
            </p>
            <PageHeader
                title={deleted ? t('groups.deletedName', { name: group.name }) : group.name}
                description={group.description === '' ? undefined : group.description}
            />
            {deleted && (
                <div className='mb-6'>
                    <Badge>{t('groups.deleted')}</Badge>
                </div>
            )}
            <div className='space-y-6'>
                <OwnedSection group={group} />
                {!deleted && <ProfileSection key={etag ?? ''} group={group} etag={etag} />}
                {!deleted && <PermissionsSection key={group.permissions.join()} group={group} />}
                <MembersSection group={group} />
                {!deleted && (
                    <Section title={t('groups.danger')} danger>
                        <div className='flex flex-wrap items-center justify-between gap-3'>
                            <p className='text-sm text-muted'>{t('groups.deleteHelp')}</p>
                            <Button variant='danger' icon='delete' onClick={() => setDeleting(true)}>
                                {t('groups.delete')}
                            </Button>
                        </div>
                    </Section>
                )}
            </div>
            <DeleteOwnerDialog
                open={deleting}
                title={t('groups.deleteTitle', { name: group.name })}
                confirmText={group.name}
                confirmLabel={t('groups.delete')}
                handlingParam='items'
                onClose={() => setDeleting(false)}
                onDelete={async query => {
                    const done = await loss.run(accept =>
                        api(`/groups/${group.id}`, {
                            method: 'DELETE',
                            query: { ...query, accept_e2e_loss: accept || undefined },
                            ifMatch: etag,
                        })
                    );
                    if (!done) {
                        return;
                    }
                    invalidate('groups');
                    invalidate('users');
                    invalidate('me');
                    toast.success(t('groups.deletedToast', { name: group.name }));
                    void navigate('/admin/groups');
                }}
            >
                {t('groups.deleteWarning')}
            </DeleteOwnerDialog>
            {loss.dialog}
        </>
    );
}
