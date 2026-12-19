import { useTranslation } from 'react-i18next';
import { NavLink, Outlet } from 'react-router';
import { PageHeader } from '../../components/PageHeader';
import { TAB_LIST, tabClass } from '../../components/styles';

/** The heading and the tabs of the personal settings around their pages. */
export function AccountLayout() {
    const { t } = useTranslation();
    const tabs = [
        { to: '/account', text: t('page.settings') },
        { to: '/account/sessions', text: t('page.sessions') },
        { to: '/account/e2e', text: t('page.e2e') },
        { to: '/account/access', text: t('page.access') },
    ];
    return (
        <>
            <PageHeader title={t('page.account')} />
            <nav aria-label={t('account.tabs')} className='mb-6'>
                <ul className={TAB_LIST}>
                    {tabs.map(tab => (
                        <li key={tab.to} className='flex'>
                            <NavLink to={tab.to} end className={({ isActive }) => tabClass(isActive)}>
                                {tab.text}
                            </NavLink>
                        </li>
                    ))}
                </ul>
            </nav>
            <Outlet />
        </>
    );
}
