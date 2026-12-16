import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Link, Navigate } from 'react-router';
import { invalidate } from '../../api/query';
import { Button, buttonClass } from '../../components/Button';
import { InlineAlert } from '../../components/InlineAlert';
import { PublicShell } from '../../components/PublicShell';
import { RecoveryCodesDialog } from '../../components/RecoveryCodesDialog';
import { TwoFactorEnrollment } from '../../components/TwoFactorEnrollment';
import { useDocumentTitle } from '../../hooks/useDocumentTitle';
import { mustEnrollTotp } from '../../lib/twoFactor';
import { logout, useMe } from '../../session/session';

/**
 * /two-factor/setup: the enrollment of two-factor authentication that the
 * policy security.totp_policy requires before any other page.
 */
export function TwoFactorSetupPage() {
    const { t } = useTranslation();
    useDocumentTitle(t('page.twoFactorSetup'));
    const me = useMe();
    const [done, setDone] = useState(false);
    const [codes, setCodes] = useState<string[] | null>(null);
    if (!mustEnrollTotp(me) && !done && codes === null) {
        return <Navigate to='/files' replace />;
    }
    return (
        <PublicShell
            actions={
                <Button size='sm' icon='logout' onClick={() => void logout()}>
                    {t('userMenu.logout')}
                </Button>
            }
        >
            <h1 className='text-2xl font-semibold tracking-tight'>{t('page.twoFactorSetup')}</h1>
            <p className='mt-2 text-sm text-muted'>{t('twoFactor.setupDescription')}</p>
            <div className='mt-6 rounded-lg border border-line bg-surface p-6'>
                {done ? (
                    <div className='space-y-4'>
                        <InlineAlert tone='success' live>
                            {t('twoFactor.enabled')}
                        </InlineAlert>
                        <Link to='/files' className={buttonClass('primary')}>
                            {t('password.continue')}
                        </Link>
                    </div>
                ) : (
                    <TwoFactorEnrollment onEnabled={setCodes} />
                )}
            </div>
            <RecoveryCodesDialog
                codes={codes}
                onDone={() => {
                    setCodes(null);
                    setDone(true);
                    invalidate('me');
                }}
            />
        </PublicShell>
    );
}
