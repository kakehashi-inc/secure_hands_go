import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { api } from '../../api/client';
import { invalidate, useQuery } from '../../api/query';
import type { Session, SessionList as SessionPage } from '../../api/types';
import { Button } from '../../components/Button';
import { ConfirmDialog } from '../../components/ConfirmDialog';
import { LoadError, Skeleton } from '../../components/Loading';
import { Section } from '../../components/PageHeader';
import { PasswordChangeForm } from '../../components/PasswordChangeForm';
import { SessionList } from '../../components/SessionList';
import { useToast } from '../../components/Toast';
import { useDocumentTitle } from '../../hooks/useDocumentTitle';
import { EmailChangeSection } from './EmailChangeSection';
import { TwoFactorSection } from './TwoFactorSection';

/** The browser sessions of the signed-in user with their revocation. */
function SessionsSection() {
    const { t } = useTranslation();
    const toast = useToast();
    const { data, error, refetch } = useQuery<SessionPage>('me/sessions', () => api<SessionPage>('/me/sessions'));
    const [revoking, setRevoking] = useState<Session | null>(null);
    const [revokeOthers, setRevokeOthers] = useState(false);
    const others = (data?.items ?? []).filter(s => !s.current).length;
    return (
        <Section
            title={t('security.sessions')}
            description={t('security.sessionsDescription')}
            actions={
                others > 0 ? (
                    <Button size='sm' variant='danger' icon='logout' onClick={() => setRevokeOthers(true)}>
                        {t('security.revokeOthers')}
                    </Button>
                ) : undefined
            }
        >
            {error !== undefined && data === undefined && <LoadError error={error} retry={refetch} />}
            {data === undefined && error === undefined && <Skeleton />}
            {data !== undefined && (
                <SessionList
                    sessions={data.items}
                    actions={s =>
                        s.current ? null : (
                            <Button size='sm' onClick={() => setRevoking(s)}>
                                {t('security.revoke')}
                            </Button>
                        )
                    }
                />
            )}
            <ConfirmDialog
                open={revoking !== null}
                title={t('security.revokeTitle')}
                confirmLabel={t('security.revoke')}
                danger
                onClose={() => setRevoking(null)}
                onConfirm={async () => {
                    if (revoking !== null) {
                        await api(`/me/sessions/${revoking.id}`, { method: 'DELETE' });
                        invalidate('me/sessions');
                        toast.success(t('security.revoked'));
                    }
                }}
            >
                {t('security.revokeConfirm')}
            </ConfirmDialog>
            <ConfirmDialog
                open={revokeOthers}
                title={t('security.revokeOthers')}
                confirmLabel={t('security.revokeOthers')}
                danger
                onClose={() => setRevokeOthers(false)}
                onConfirm={async () => {
                    await api('/me/sessions/revoke-others', { method: 'POST' });
                    invalidate('me/sessions');
                    toast.success(t('security.revokedOthers'));
                }}
            >
                {t('security.revokeOthersConfirm')}
            </ConfirmDialog>
        </Section>
    );
}

/**
 * /account/security: the login ID, the password, two-factor authentication
 * and the browser sessions.
 */
export function SecurityPage() {
    const { t } = useTranslation();
    useDocumentTitle(t('page.security'));
    return (
        <div className='space-y-6'>
            <EmailChangeSection />
            <Section title={t('security.password')}>
                <div className='max-w-md'>
                    <PasswordChangeForm />
                </div>
            </Section>
            <TwoFactorSection />
            <SessionsSection />
        </div>
    );
}
