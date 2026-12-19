import { useState, type FormEvent, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import { api } from '../../../api/client';
import { invalidate, useQuery } from '../../../api/query';
import type { AdminUserDetail, ApiKeyPage, GeneratedPassword, SessionList as SessionPage } from '../../../api/types';
import { Button } from '../../../components/Button';
import { ConfirmDialog } from '../../../components/ConfirmDialog';
import { CopyField } from '../../../components/CopyField';
import { Dialog } from '../../../components/Dialog';
import { FieldRow } from '../../../components/FieldRow';
import { FormRows } from '../../../components/FormRows';
import { InlineAlert } from '../../../components/InlineAlert';
import { LoadError, Skeleton } from '../../../components/Loading';
import { Section } from '../../../components/PageHeader';
import { RadioRow } from '../../../components/RadioRow';
import { SessionList } from '../../../components/SessionList';
import { CONTROL_HEIGHT, INPUT_INLINE, TEXT_LINK } from '../../../components/styles';
import { useToast } from '../../../components/Toast';
import { errorMessage, fieldErrors } from '../../../lib/errors';
import { useMe } from '../../../session/session';
import { ApiKeyTable } from '../../apikeys/ApiKeysPage';
import { userKey } from './UserProfileSection';

/** Sets a new password of a user: generated (shown once) or typed. */
function ReissueDialog({ user, open, onClose }: { user: AdminUserDetail; open: boolean; onClose: () => void }) {
    const { t } = useTranslation();
    const [mode, setMode] = useState<'generate' | 'set'>('generate');
    const [password, setPassword] = useState('');
    const [fieldError, setFieldError] = useState<string | undefined>();
    const [error, setError] = useState<string | null>(null);
    const [busy, setBusy] = useState(false);
    const [generated, setGenerated] = useState<string | null>(null);
    const [done, setDone] = useState(false);

    const close = () => {
        setMode('generate');
        setPassword('');
        setFieldError(undefined);
        setError(null);
        setGenerated(null);
        setDone(false);
        onClose();
    };

    const submit = async (e: FormEvent) => {
        e.preventDefault();
        if (mode === 'set' && password === '') {
            setFieldError(t('validation.required'));
            return;
        }
        setFieldError(undefined);
        setBusy(true);
        setError(null);
        try {
            const res = await api<GeneratedPassword>(`/users/${user.id}/password-reissue`, {
                method: 'POST',
                body: mode === 'generate' ? { generate_password: true } : { password },
            });
            setGenerated(res.password ?? null);
            setDone(true);
            invalidate(userKey(user.id));
        } catch (err) {
            const fields = fieldErrors(t, err, { password: 'password' });
            if (fields.password !== undefined) {
                setFieldError(fields.password);
            } else {
                setError(errorMessage(t, err));
            }
        } finally {
            setBusy(false);
        }
    };

    if (done) {
        return (
            <Dialog
                open={open}
                title={t('users.reissueDone')}
                onClose={close}
                footer={
                    <Button variant='primary' onClick={close}>
                        {t('common.close')}
                    </Button>
                }
            >
                <p>{t('users.reissueDoneText')}</p>
                {generated !== null && (
                    <>
                        <InlineAlert tone='warning'>{t('users.passwordShownOnce')}</InlineAlert>
                        <CopyField label={t('users.newPassword')} value={generated} />
                    </>
                )}
            </Dialog>
        );
    }
    return (
        <Dialog
            open={open}
            title={t('users.reissue')}
            onClose={close}
            size='lg'
            onSubmit={e => void submit(e)}
            footer={
                <>
                    <Button onClick={close}>{t('common.cancel')}</Button>
                    <Button type='submit' variant='primary' busy={busy}>
                        {t('users.reissue')}
                    </Button>
                </>
            }
        >
            <p className='text-sm text-muted'>{t('users.reissueHelp')}</p>
            <FormRows>
                <RadioRow<'generate' | 'set'>
                    label={t('users.newPassword')}
                    value={mode}
                    onChange={setMode}
                    error={fieldError ?? null}
                    options={[
                        { value: 'generate', label: t('users.passwordGenerate') },
                        {
                            value: 'set',
                            label: t('users.passwordSet'),
                            note: t('password.rule'),
                            control: (_, errorId) => (
                                <input
                                    type='password'
                                    autoComplete='new-password'
                                    aria-label={t('users.password')}
                                    aria-invalid={fieldError !== undefined || undefined}
                                    aria-describedby={errorId}
                                    className={`${INPUT_INLINE} w-72`}
                                    value={password}
                                    onChange={e => {
                                        setPassword(e.currentTarget.value);
                                        setMode('set');
                                    }}
                                />
                            ),
                        },
                    ]}
                />
            </FormRows>
            {error !== null && (
                <InlineAlert tone='danger' live>
                    {error}
                </InlineAlert>
            )}
        </Dialog>
    );
}

/** A row with a state and the operation that changes it, and what the operation does. */
function StateRow({
    label,
    state,
    action,
    help,
}: {
    label: string;
    state?: string;
    action?: ReactNode;
    help?: string;
}) {
    return (
        <FieldRow label={label}>
            <div className={`flex ${CONTROL_HEIGHT} flex-wrap items-center gap-x-4 gap-y-1`}>
                {state !== undefined && <span>{state}</span>}
                {action}
            </div>
            {help !== undefined && <p className='mt-1 text-sm text-muted'>{help}</p>}
        </FieldRow>
    );
}

/**
 * How a user signs in: the password with its reissue, two-factor
 * authentication with its reset, the browser sessions and the API keys.
 */
export function UserLoginSections({ user, self }: { user: AdminUserDetail; self: boolean }) {
    const { t } = useTranslation();
    const me = useMe();
    const toast = useToast();
    const [reissuing, setReissuing] = useState(false);
    const [revokingAll, setRevokingAll] = useState(false);
    const [resettingTotp, setResettingTotp] = useState(false);
    const sessionsKey = `${userKey(user.id)}/sessions`;
    const sessions = useQuery<SessionPage>(sessionsKey, () => api<SessionPage>(`/users/${user.id}/sessions`));
    const keys = useQuery<ApiKeyPage>(`api-keys?user_id=${user.id}`, () =>
        api<ApiKeyPage>('/api-keys', { query: { user_id: user.id, limit: 50 } })
    );
    return (
        <div className='space-y-6'>
            <Section title={t('users.security')}>
                <FormRows>
                    {self ? (
                        <StateRow
                            label={t('users.password')}
                            action={
                                <Link to='/account' className={TEXT_LINK}>
                                    {t('users.ownSettings')}
                                </Link>
                            }
                        />
                    ) : (
                        <StateRow
                            label={t('users.password')}
                            action={
                                <Button size='sm' onClick={() => setReissuing(true)}>
                                    {t('users.reissue')}
                                </Button>
                            }
                            help={t('users.reissueHelp')}
                        />
                    )}
                    <StateRow
                        label={t('users.totp')}
                        state={user.totp_enabled ? t('users.totpOn') : t('users.totpOff')}
                        action={
                            !self &&
                            user.totp_enabled && (
                                <Button size='sm' variant='danger' onClick={() => setResettingTotp(true)}>
                                    {t('users.resetTotp')}
                                </Button>
                            )
                        }
                        help={!self && user.totp_enabled ? t('users.resetTotpHelp') : undefined}
                    />
                </FormRows>
                <ReissueDialog user={user} open={reissuing} onClose={() => setReissuing(false)} />
                <ConfirmDialog
                    open={resettingTotp}
                    title={t('users.resetTotp')}
                    confirmLabel={t('users.resetTotp')}
                    danger
                    onClose={() => setResettingTotp(false)}
                    onConfirm={async () => {
                        await api(`/users/${user.id}/totp-reset`, { method: 'POST' });
                        invalidate(userKey(user.id));
                        toast.success(t('users.resetTotpDone'));
                    }}
                >
                    {t('users.resetTotpConfirm')}
                </ConfirmDialog>
            </Section>
            <Section
                title={t('users.sessions')}
                actions={
                    (sessions.data?.items.length ?? 0) > 0 ? (
                        <Button size='sm' variant='danger' onClick={() => setRevokingAll(true)}>
                            {t('users.revokeSessions')}
                        </Button>
                    ) : undefined
                }
            >
                {sessions.error !== undefined && sessions.data === undefined && (
                    <LoadError error={sessions.error} retry={sessions.refetch} />
                )}
                {sessions.data === undefined && sessions.error === undefined && <Skeleton />}
                {sessions.data !== undefined &&
                    (sessions.data.items.length === 0 ? (
                        <p className='text-muted'>{t('users.noSessions')}</p>
                    ) : (
                        <SessionList sessions={sessions.data.items} />
                    ))}
                <ConfirmDialog
                    open={revokingAll}
                    title={t('users.revokeSessions')}
                    confirmLabel={t('users.revokeSessions')}
                    danger
                    onClose={() => setRevokingAll(false)}
                    onConfirm={async () => {
                        await api(`/users/${user.id}/sessions`, { method: 'DELETE' });
                        invalidate(sessionsKey);
                        toast.success(t('users.sessionsRevoked'));
                    }}
                >
                    {self ? t('users.revokeSessionsSelf') : t('users.revokeSessionsConfirm')}
                </ConfirmDialog>
            </Section>
            <Section title={t('users.apiKeys')}>
                {keys.error !== undefined && keys.data === undefined && (
                    <LoadError error={keys.error} retry={keys.refetch} />
                )}
                {keys.data === undefined && keys.error === undefined && <Skeleton />}
                {keys.data !== undefined &&
                    (keys.data.items.length === 0 ? (
                        <p className='text-muted'>{t('users.noApiKeys')}</p>
                    ) : (
                        <ApiKeyTable inset keys={keys.data.items} showOwner={false} me={me} />
                    ))}
            </Section>
        </div>
    );
}
