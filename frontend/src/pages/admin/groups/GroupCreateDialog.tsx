import { useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { useNavigate } from 'react-router';
import { api, isApiError } from '../../../api/client';
import { invalidate } from '../../../api/query';
import type { GroupCreate, GroupDetail, Permission } from '../../../api/types';
import { Button } from '../../../components/Button';
import { Dialog } from '../../../components/Dialog';
import { FieldRow } from '../../../components/FieldRow';
import { FormRows } from '../../../components/FormRows';
import { InlineAlert } from '../../../components/InlineAlert';
import { PermissionChecks } from '../../../components/PermissionChecks';
import { TextAreaRow, TextRow } from '../../../components/TextRow';
import { useToast } from '../../../components/Toast';
import { errorMessage, fieldErrors } from '../../../lib/errors';
import { MAX_GROUP_DESCRIPTION, MAX_GROUP_NAME, splitEmails } from '../../../lib/names';

/** /admin/groups/new: creates a group with its members and permissions in one request. */
export function GroupCreateDialog() {
    const { t } = useTranslation();
    const navigate = useNavigate();
    const toast = useToast();
    const [name, setName] = useState('');
    const [description, setDescription] = useState('');
    const [permissions, setPermissions] = useState<Permission[]>([]);
    const [members, setMembers] = useState('');
    const [errors, setErrors] = useState<Record<string, string | undefined>>({});
    const [error, setError] = useState<string | null>(null);
    const [busy, setBusy] = useState(false);

    const close = () => void navigate('/admin/groups');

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
        const body: GroupCreate = { name, description, permissions };
        const emails = splitEmails(members);
        if (emails.length > 0) {
            body.member_emails = emails;
        }
        setBusy(true);
        setError(null);
        try {
            const group = await api<GroupDetail>('/groups', { method: 'POST', body });
            invalidate('groups');
            toast.success(t('groups.created', { name: group.name }));
            void navigate(`/admin/groups/${group.id}`);
        } catch (err) {
            const fields = fieldErrors(t, err, { member_emails: 'list' });
            if (Object.keys(fields).length > 0) {
                setErrors(fields);
            } else if (isApiError(err, 'not_found')) {
                setErrors({ member_emails: t('groups.memberNotFound') });
            } else {
                setError(errorMessage(t, err));
            }
        } finally {
            setBusy(false);
        }
    };

    return (
        <Dialog
            open
            title={t('groups.create')}
            onClose={close}
            onSubmit={e => void submit(e)}
            size='lg'
            footer={
                <>
                    <Button onClick={close}>{t('common.cancel')}</Button>
                    <Button type='submit' variant='primary' busy={busy}>
                        {t('groups.createSubmit')}
                    </Button>
                </>
            }
        >
            <FormRows>
                <TextRow
                    label={t('groups.name')}
                    data-autofocus
                    value={name}
                    onChange={e => setName(e.currentTarget.value)}
                    error={errors.name}
                    description={t('groups.nameHelp')}
                    autoComplete='off'
                />
                <TextAreaRow
                    label={t('groups.descriptionLabel')}
                    optional
                    rows={2}
                    value={description}
                    onChange={e => setDescription(e.currentTarget.value)}
                    error={errors.description}
                />
                <TextAreaRow
                    label={t('groups.members')}
                    optional
                    rows={2}
                    value={members}
                    onChange={e => setMembers(e.currentTarget.value)}
                    error={errors.member_emails}
                    description={t('groups.initialMembersHelp')}
                    spellCheck={false}
                    autoCapitalize='none'
                />
                <FieldRow label={t('groups.permissions')} optional>
                    <PermissionChecks value={permissions} onChange={setPermissions} />
                </FieldRow>
            </FormRows>
            {error !== null && (
                <InlineAlert tone='danger' live>
                    {error}
                </InlineAlert>
            )}
        </Dialog>
    );
}
