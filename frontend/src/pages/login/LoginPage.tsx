import { useTranslation } from 'react-i18next';
import { useDocumentTitle } from '../../hooks/useDocumentTitle';

/** /login: signing in. */
export function LoginPage() {
    const { t } = useTranslation();
    useDocumentTitle(t('page.login'));
    return <h1 className='text-2xl font-semibold tracking-tight'>{t('page.login')}</h1>;
}
