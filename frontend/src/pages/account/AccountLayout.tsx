import { useTranslation } from 'react-i18next';
import { NavLink, Outlet } from 'react-router';
import { PageHeader } from '../../components/PageHeader';
import { FOCUS_RING } from '../../components/styles';

function tabClass({ isActive }: { isActive: boolean }): string {
    return (
        `-mb-px inline-flex items-center border-b-2 px-3 py-2 text-sm font-medium whitespace-nowrap ${FOCUS_RING} ` +
        (isActive ? 'border-accent text-ink' : 'border-transparent text-muted hover:text-ink')
    );
}

/** The heading and the tabs of the personal settings around their pages. */
export function AccountLayout() {
    const { t } = useTranslation();
    return (
        <>
            <PageHeader title={t('page.account')} />
            <nav aria-label={t('account.tabs')} className='mb-6 overflow-x-auto border-b border-line'>
                <ul className='flex gap-2'>
                    <li>
                        <NavLink to='/account/preferences' className={tabClass}>
                            {t('page.preferences')}
                        </NavLink>
                    </li>
                    <li>
                        <NavLink to='/account/security' className={tabClass}>
                            {t('page.security')}
                        </NavLink>
                    </li>
                    <li>
                        <NavLink to='/account/e2e' className={tabClass}>
                            {t('page.e2e')}
                        </NavLink>
                    </li>
                </ul>
            </nav>
            <Outlet />
        </>
    );
}
