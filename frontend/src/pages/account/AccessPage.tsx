import { useTranslation } from 'react-i18next';
import { api } from '../../api/client';
import { useQuery } from '../../api/query';
import type { Me, MyGroupList, Permission } from '../../api/types';
import { Badge } from '../../components/Badge';
import { LoadError, Skeleton } from '../../components/Loading';
import { Section } from '../../components/PageHeader';
import { QuotaSummary } from '../../components/QuotaSummary';
import { UserLabel } from '../../components/UserLabel';
import { useDocumentTitle } from '../../hooks/useDocumentTitle';
import { isAdmin, useMe } from '../../session/session';

/** The permissions of me with where each one comes from. */
function PermissionList({ me }: { me: Me }) {
    const { t } = useTranslation();
    if (isAdmin(me)) {
        return <p className='text-base'>{t('preferences.adminHasAll')}</p>;
    }
    if (me.effective_permissions.length === 0) {
        return <p className='text-base text-muted'>{t('preferences.noPermissions')}</p>;
    }
    const groupName = new Map(me.groups.map(g => [g.id, g.name]));
    const sources = (p: Permission): string[] => {
        const list = me.permissions.includes(p) ? [t('preferences.direct')] : [];
        for (const gp of me.group_permissions) {
            if (gp.permissions.includes(p)) {
                list.push(groupName.get(gp.group_id) ?? `#${gp.group_id}`);
            }
        }
        return list;
    };
    return (
        <ul className='grid gap-x-6 gap-y-3 sm:grid-cols-2'>
            {me.effective_permissions.map(p => (
                <li key={p} className='text-base'>
                    <span className='font-medium'>{t(`permissions.${p}`)}</span>
                    <span className='block text-sm wrap-anywhere text-muted'>
                        {t('preferences.grantedBy', { sources: sources(p).join(', ') })}
                    </span>
                </li>
            ))}
        </ul>
    );
}

/** The groups of the signed-in user, read only. */
function MyGroups() {
    const { t } = useTranslation();
    const { data, error, refetch } = useQuery<MyGroupList>('me/groups', () => api<MyGroupList>('/me/groups'));
    if (error !== undefined && data === undefined) {
        return <LoadError error={error} retry={refetch} />;
    }
    if (data === undefined) {
        return <Skeleton />;
    }
    if (data.items.length === 0) {
        return <p className='text-sm text-muted'>{t('preferences.noGroups')}</p>;
    }
    return (
        <ul className='space-y-4'>
            {data.items.map(g => (
                <li key={g.id} className='rounded-md bg-subtle p-4'>
                    <p className='font-medium wrap-anywhere'>{g.name}</p>
                    {g.description !== '' && (
                        <p className='mt-1 text-sm wrap-anywhere whitespace-pre-line text-muted'>{g.description}</p>
                    )}
                    <div className='mt-2 flex flex-wrap gap-1.5'>
                        {g.permissions.length === 0 ? (
                            <span className='text-sm text-muted'>{t('preferences.groupNoPermissions')}</span>
                        ) : (
                            g.permissions.map(p => (
                                <Badge key={p} tone='accent'>
                                    {t(`permissions.${p}`)}
                                </Badge>
                            ))
                        )}
                    </div>
                    <p className='mt-2 text-sm text-muted'>{t('preferences.members')}</p>
                    <ul className='mt-1 flex flex-wrap gap-x-3 gap-y-1 text-sm'>
                        {g.members.map(m => (
                            <li key={m.id}>
                                <UserLabel user={{ id: m.id, display_name: m.display_name, deleted: m.deleted }} />
                            </li>
                        ))}
                    </ul>
                </li>
            ))}
        </ul>
    );
}

/** /account/access: the storage, the role with its permissions and the groups of the signed-in user, read only. */
export function AccessPage() {
    const { t } = useTranslation();
    useDocumentTitle(t('page.access'));
    const me = useMe();
    return (
        <div className='space-y-6'>
            <Section title={t('preferences.storage')}>
                <QuotaSummary quota={me.quota} />
            </Section>
            <Section title={t('preferences.access')}>
                <p className='text-base font-medium'>{t(`roles.${me.role}`)}</p>
                <PermissionList me={me} />
            </Section>
            <Section title={t('preferences.groups')} description={t('preferences.groupsDescription')}>
                <MyGroups />
            </Section>
        </div>
    );
}
