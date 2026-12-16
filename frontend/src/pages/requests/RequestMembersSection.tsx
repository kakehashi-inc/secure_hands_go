import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { api, isApiError } from '../../api/client';
import { invalidate, useQuery } from '../../api/query';
import { requestKey } from '../../api/requests';
import type { FileRequest, FileRequestMembers } from '../../api/types';
import { InlineAlert } from '../../components/InlineAlert';
import { LoadError, Skeleton } from '../../components/Loading';
import { Section } from '../../components/PageHeader';
import { useToast } from '../../components/Toast';
import { errorMessage } from '../../lib/errors';
import { MAX_REQUEST_MEMBERS } from '../../lib/requestForm';
import { MemberList, MemberPicker, type PickedGroup, type PickedUser } from './MemberPicker';

/** Returns the query key of the members of the link id. */
function membersKey(id: number): string {
    return `${requestKey(id)}/members`;
}

/**
 * The members of a link (users and groups), who see its received files and
 * may change its settings. Those who manage the link add and remove them.
 */
export function RequestMembersSection({ request, manage }: { request: FileRequest; manage: boolean }) {
    const { t } = useTranslation();
    const toast = useToast();
    const key = membersKey(request.id);
    const { data, error, refetch } = useQuery<FileRequestMembers>(key, () =>
        api<FileRequestMembers>(`/file-requests/${request.id}/members`)
    );
    const [failure, setFailure] = useState<string | null>(null);

    const change = async (path: string, method: 'PUT' | 'DELETE', done: string) => {
        setFailure(null);
        try {
            await api(path, { method });
            invalidate(key);
            invalidate('requests');
            toast.success(done);
        } catch (e) {
            const tooMany =
                isApiError(e, 'validation_failed') && (e.params.errors ?? []).some(x => x.field === 'members');
            setFailure(tooMany ? t('requests.members.tooMany', { limit: MAX_REQUEST_MEMBERS }) : errorMessage(t, e));
        }
    };
    const base = `/file-requests/${request.id}`;
    const count = (data?.users.length ?? 0) + (data?.groups.length ?? 0);

    return (
        <Section title={t('requests.members.title')} description={t('requests.members.help')}>
            {error !== undefined && data === undefined && <LoadError error={error} retry={refetch} />}
            {data === undefined && error === undefined && <Skeleton lines={2} />}
            {data !== undefined && (
                <MemberList
                    users={data.users}
                    groups={data.groups}
                    onRemoveUser={
                        manage
                            ? (u: PickedUser) =>
                                  void change(
                                      `${base}/members/${u.id}`,
                                      'DELETE',
                                      t('requests.members.removed', { name: u.display_name })
                                  )
                            : undefined
                    }
                    onRemoveGroup={
                        manage
                            ? (g: PickedGroup) =>
                                  void change(
                                      `${base}/member-groups/${g.id}`,
                                      'DELETE',
                                      t('requests.members.removed', { name: g.name })
                                  )
                            : undefined
                    }
                />
            )}
            {manage &&
                data !== undefined &&
                (count < MAX_REQUEST_MEMBERS ? (
                    <MemberPicker
                        onAddUser={u =>
                            void change(
                                `${base}/members/${u.id}`,
                                'PUT',
                                t('requests.members.added', { name: u.display_name })
                            )
                        }
                        onAddGroup={g =>
                            void change(
                                `${base}/member-groups/${g.id}`,
                                'PUT',
                                t('requests.members.added', { name: g.name })
                            )
                        }
                    />
                ) : (
                    <p className='text-sm text-muted'>
                        {t('requests.members.tooMany', { limit: MAX_REQUEST_MEMBERS })}
                    </p>
                ))}
            {failure !== null && (
                <InlineAlert tone='danger' live>
                    {failure}
                </InlineAlert>
            )}
        </Section>
    );
}
