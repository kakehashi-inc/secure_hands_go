import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { api, apiFetch, type ApiResponse } from '../../../api/client';
import { invalidate, setQueryData } from '../../../api/query';
import type { AdminUserDetail, Permission, Role } from '../../../api/types';
import { Badge } from '../../../components/Badge';
import { Button } from '../../../components/Button';
import { ConfirmDialog } from '../../../components/ConfirmDialog';
import { useE2ELossConfirm } from '../../../components/E2ELossConfirm';
import { RadioGroup } from '../../../components/Field';
import { InlineAlert } from '../../../components/InlineAlert';
import { Section } from '../../../components/PageHeader';
import { PermissionChecks } from '../../../components/PermissionChecks';
import { useToast } from '../../../components/Toast';
import { errorMessage } from '../../../lib/errors';
import { userKey } from './UserProfileSection';

/** The role of a user, the permissions given to the user and the ones that come from groups. */
export function UserAccessSection({ user, etag, self }: { user: AdminUserDetail; etag: string | null; self: boolean }) {
    const { t } = useTranslation();
    const toast = useToast();
    const loss = useE2ELossConfirm();
    const [role, setRole] = useState<Role>(user.role);
    const [confirming, setConfirming] = useState(false);
    const [permissions, setPermissions] = useState<Permission[]>(user.permissions);
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState<string | null>(null);
    const groupName = new Map(user.groups.map(g => [g.id, g.name]));

    const savePermissions = async () => {
        setBusy(true);
        setError(null);
        try {
            await api(`/users/${user.id}/permissions`, { method: 'PUT', body: { permissions } });
            invalidate(userKey(user.id));
            toast.success(t('common.saved'));
        } catch (e) {
            setError(errorMessage(t, e));
        } finally {
            setBusy(false);
        }
    };

    return (
        <Section title={t('users.access')}>
            <div className='flex flex-wrap items-end gap-4'>
                <RadioGroup<Role>
                    legend={t('settings.role')}
                    name={`role-${user.id}`}
                    inline
                    value={role}
                    onChange={setRole}
                    options={[
                        { value: 'user', label: t('roles.user') },
                        { value: 'admin', label: t('roles.admin') },
                    ]}
                />
                <Button size='sm' disabled={role === user.role} onClick={() => setConfirming(true)}>
                    {t('users.changeRole')}
                </Button>
            </div>
            {user.role === 'admin' ? (
                <p className='text-sm text-muted'>{t('users.adminHasAll')}</p>
            ) : (
                <>
                    <PermissionChecks
                        legend={t('users.directPermissions')}
                        value={permissions}
                        onChange={setPermissions}
                    />
                    <Button
                        size='sm'
                        variant='primary'
                        busy={busy}
                        disabled={permissions.join() === user.permissions.join()}
                        onClick={() => void savePermissions()}
                    >
                        {t('users.savePermissions')}
                    </Button>
                    {error !== null && (
                        <InlineAlert tone='danger' live>
                            {error}
                        </InlineAlert>
                    )}
                    <div>
                        <p className='mb-2 text-sm font-medium'>{t('users.groupPermissions')}</p>
                        {user.group_permissions.every(gp => gp.permissions.length === 0) ? (
                            <p className='text-sm text-muted'>{t('common.none')}</p>
                        ) : (
                            <ul className='space-y-2'>
                                {user.group_permissions
                                    .filter(gp => gp.permissions.length > 0)
                                    .map(gp => (
                                        <li key={gp.group_id} className='flex flex-wrap items-center gap-1.5 text-sm'>
                                            <span className='mr-1'>
                                                {groupName.get(gp.group_id) ?? `#${gp.group_id}`}:
                                            </span>
                                            {gp.permissions.map(p => (
                                                <Badge key={p} tone='accent'>
                                                    {t(`permissions.${p}`)}
                                                </Badge>
                                            ))}
                                        </li>
                                    ))}
                            </ul>
                        )}
                    </div>
                </>
            )}
            <ConfirmDialog
                open={confirming}
                title={role === 'admin' ? t('users.promoteTitle') : t('users.demoteTitle')}
                confirmLabel={t('users.changeRole')}
                danger={self}
                onClose={() => setConfirming(false)}
                onConfirm={async () => {
                    const out: { res?: ApiResponse<AdminUserDetail> } = {};
                    const done = await loss.run(async accept => {
                        out.res = await apiFetch<AdminUserDetail>(`/users/${user.id}`, {
                            method: 'PATCH',
                            body: accept ? { role, accept_e2e_loss: true } : { role },
                            ifMatch: etag,
                        });
                    });
                    if (!done || out.res === undefined) {
                        return;
                    }
                    setQueryData(userKey(user.id), out.res);
                    invalidate('me');
                    toast.success(t('common.saved'));
                }}
            >
                {role === 'admin'
                    ? t('users.promoteConfirm')
                    : self
                      ? t('users.demoteSelfConfirm')
                      : t('users.demoteConfirm')}
            </ConfirmDialog>
            {loss.dialog}
        </Section>
    );
}
