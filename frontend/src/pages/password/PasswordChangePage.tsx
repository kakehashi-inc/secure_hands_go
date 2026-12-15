import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Link, Navigate } from 'react-router';
import { Button, buttonClass } from '../../components/Button';
import { PasswordChangeForm } from '../../components/PasswordChangeForm';
import { PublicShell } from '../../components/PublicShell';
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
            <h1 className='text-2xl font-semibold tracking-tight'>{t('page.passwordChange')}</h1>
            <p className='mt-2 text-sm text-muted'>{t('password.requiredDescription')}</p>
            <div className='mt-6 rounded-lg border border-line bg-surface p-6'>
                <PasswordChangeForm onDone={() => setDone(true)} />
                {done && (
                    <Link to='/files' className={`${buttonClass('primary')} mt-4`}>
                        {t('password.continue')}
                    </Link>
                )}
            </div>
        </PublicShell>
    );
}
