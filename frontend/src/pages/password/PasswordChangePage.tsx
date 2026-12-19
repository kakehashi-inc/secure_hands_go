import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Link, Navigate } from 'react-router';
import { Button, buttonClass } from '../../components/Button';
import { FocusCard } from '../../components/FocusCard';
import { PasswordChangeForm } from '../../components/PasswordChangeForm';
import { PublicShell } from '../../components/PublicShell';
import { FOCUS_FORM } from '../../components/styles';
import { useDocumentTitle } from '../../hooks/useDocumentTitle';
import { logout, useMe } from '../../session/session';

/**
 * /password/change: the password change that a user must make before any
 * other page (after the account was created or its password reissued).
 */
export function PasswordChangePage() {
    const { t } = useTranslation();
    useDocumentTitle(t('page.passwordChange'));
    const me = useMe();
    const [done, setDone] = useState(false);
    if (!me.must_change_password && !done) {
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
            <FocusCard title={t('page.passwordChange')} subtitle={done ? undefined : t('password.requiredDescription')}>
                <div className={FOCUS_FORM}>
                    <PasswordChangeForm onDone={() => setDone(true)} />
                </div>
                {done && (
                    <Link to='/files' className={buttonClass('primary', 'lg')}>
                        {t('password.continue')}
                    </Link>
                )}
            </FocusCard>
        </PublicShell>
    );
}
