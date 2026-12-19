import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { api } from '../../api/client';
import { invalidate, useQuery } from '../../api/query';
import type { Session, SessionList as SessionPage } from '../../api/types';
import { Button } from '../../components/Button';
import { ConfirmDialog } from '../../components/ConfirmDialog';
import { LoadError, Skeleton } from '../../components/Loading';
import { Section } from '../../components/PageHeader';
import { SessionList } from '../../components/SessionList';
import { useToast } from '../../components/Toast';
import { useDocumentTitle } from '../../hooks/useDocumentTitle';

/** /account/sessions: the browser sessions of the signed-in user with their revocation. */
export function SessionsPage() {
    const { t } = useTranslation();
    useDocumentTitle(t('page.sessions'));
    const toast = useToast();
    const { data, error, refetch } = useQuery<SessionPage>('me/sessions', () => api<SessionPage>('/me/sessions'));
    const [revoking, setRevoking] = useState<Session | null>(null);
    const [revokeOthers, setRevokeOthers] = useState(false);
    const others = (data?.items ?? []).filter(s => !s.current).length;
    return (
        <>
            <Section
                title={t('security.sessions')}
                description={t('security.sessionsDescription')}
                actions={
                    others > 0 ? (
                        <Button size='sm' variant='danger' onClick={() => setRevokeOthers(true)}>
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
            </Section>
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
        </>
    );
}
