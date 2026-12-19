import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { api, apiFetch, type ApiResponse } from '../../../api/client';
import { invalidate, setQueryData } from '../../../api/query';
import type { AdminUserDetail, Permission, Role } from '../../../api/types';
import { Badge } from '../../../components/Badge';
import { Button } from '../../../components/Button';
import { ConfirmDialog } from '../../../components/ConfirmDialog';
import { useE2ELossConfirm } from '../../../components/E2ELossConfirm';
import { FieldRow } from '../../../components/FieldRow';
import { FormRows } from '../../../components/FormRows';
import { InlineAlert } from '../../../components/InlineAlert';
import { Section } from '../../../components/PageHeader';
import { PermissionChecks } from '../../../components/PermissionChecks';
import { CONTROL_HEIGHT } from '../../../components/styles';
import { useToast } from '../../../components/Toast';
import { errorMessage } from '../../../lib/errors';
import { userKey } from './UserProfileSection';

/** The permissions that the groups of a user give, group by group. */
function GroupPermissions({ user }: { user: AdminUserDetail }) {
    const { t } = useTranslation();
    const groupName = new Map(user.groups.map(g => [g.id, g.name]));
    const given = user.group_permissions.filter(gp => gp.permissions.length > 0);
    if (given.length === 0) {
        return <p className={`flex ${CONTROL_HEIGHT} items-center text-muted`}>{t('common.none')}</p>;
    }
    return (
        <ul className='space-y-1.5 pt-2'>
            {given.map(gp => (
                <li key={gp.group_id} className='flex flex-wrap items-center gap-1.5'>
                    <span className='mr-1 wrap-anywhere'>{groupName.get(gp.group_id) ?? `#${gp.group_id}`}:</span>
                    {gp.permissions.map(p => (
                        <Badge key={p}>{t(`permissions.${p}`)}</Badge>
                    ))}
                </li>
            ))}
        </ul>
    );
}

/** The role of a user, the permissions given to the user and the ones that come from groups. */
export function UserAccessSection({ user, etag, self }: { user: AdminUserDetail; etag: string | null; self: boolean }) {
    const { t } = useTranslation();
    const toast = useToast();
    const loss = useE2ELossConfirm();
    // The role that the button gives.
    const next: Role = user.role === 'admin' ? 'user' : 'admin';
    const [confirming, setConfirming] = useState(false);
    const [permissions, setPermissions] = useState<Permission[]>(user.permissions);
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState<string | null>(null);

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
            <FormRows>
                <FieldRow label={t('settings.role')}>
                    <div className={`flex ${CONTROL_HEIGHT} flex-wrap items-center gap-x-4 gap-y-1`}>
                        <span>{t(`roles.${user.role}`)}</span>
                        <Button size='sm' onClick={() => setConfirming(true)}>
                            {t('users.changeRole')}
                        </Button>
                        {user.role === 'admin' && <span className='text-sm text-muted'>{t('users.adminHasAll')}</span>}
                    </div>
                </FieldRow>
                {user.role !== 'admin' && (
                    <>
                        <FieldRow label={t('users.directPermissions')}>
                            <PermissionChecks value={permissions} onChange={setPermissions} />
                        </FieldRow>
                        <FieldRow label={t('users.groupPermissions')}>
                            <GroupPermissions user={user} />
                        </FieldRow>
                    </>
                )}
            </FormRows>
            {user.role !== 'admin' && (
                <>
                    {error !== null && (
                        <InlineAlert tone='danger' live>
                            {error}
                        </InlineAlert>
                    )}
                    <div className='flex justify-end'>
                        <Button
                            variant='primary'
                            busy={busy}
                            disabled={permissions.join() === user.permissions.join()}
                            onClick={() => void savePermissions()}
                        >
                            {t('users.savePermissions')}
                        </Button>
                    </div>
                </>
            )}
            <ConfirmDialog
                open={confirming}
                title={next === 'admin' ? t('users.promoteTitle') : t('users.demoteTitle')}
                confirmLabel={t('users.changeRole')}
                danger={self}
                onClose={() => setConfirming(false)}
                onConfirm={async () => {
                    const out: { res?: ApiResponse<AdminUserDetail> } = {};
                    const done = await loss.run(async accept => {
                        out.res = await apiFetch<AdminUserDetail>(`/users/${user.id}`, {
                            method: 'PATCH',
                            body: accept ? { role: next, accept_e2e_loss: true } : { role: next },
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
                {next === 'admin'
                    ? t('users.promoteConfirm')
                    : self
                      ? t('users.demoteSelfConfirm')
                      : t('users.demoteConfirm')}
            </ConfirmDialog>
            {loss.dialog}
        </Section>
    );
}
