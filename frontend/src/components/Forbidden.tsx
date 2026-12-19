import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import { useDocumentTitle } from '../hooks/useDocumentTitle';
import { buttonClass } from './Button';
import { FocusCard } from './FocusCard';

/** The page shown in place of a page that the user may not open. */
export function Forbidden() {
    const { t } = useTranslation();
    useDocumentTitle(t('page.forbidden'));
    return (
        <FocusCard icon='lock' title={t('page.forbidden')} subtitle={t('forbidden.description')}>
            <Link to='/files' className={buttonClass('primary', 'lg')}>
                {t('notFound.back')}
            </Link>
        </FocusCard>
    );
}
