import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import { buttonClass } from '../../components/Button';
import { FocusCard } from '../../components/FocusCard';
import { useDocumentTitle } from '../../hooks/useDocumentTitle';

/** Every path that no page matches. */
export function NotFoundPage() {
    const { t } = useTranslation();
    useDocumentTitle(t('page.notFound'));
    return (
        <FocusCard icon='search_off' title={t('page.notFound')} subtitle={t('notFound.description')}>
            <Link to='/files' className={buttonClass('primary', 'lg')}>
                {t('notFound.back')}
            </Link>
        </FocusCard>
    );
}
