import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Link, Navigate } from 'react-router';
import { invalidate } from '../../api/query';
import { Button, buttonClass } from '../../components/Button';
import { FocusCard } from '../../components/FocusCard';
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
            <FocusCard title={t('page.twoFactorSetup')} subtitle={done ? undefined : t('twoFactor.setupDescription')}>
                {done ? (
                    <>
                        <InlineAlert tone='success' live>
                            {t('twoFactor.enabled')}
                        </InlineAlert>
                        <Link to='/files' className={buttonClass('primary', 'lg')}>
                            {t('password.continue')}
                        </Link>
                    </>
                ) : (
                    <div className='w-full text-left'>
                        <TwoFactorEnrollment onEnabled={setCodes} />
                    </div>
                )}
            </FocusCard>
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
