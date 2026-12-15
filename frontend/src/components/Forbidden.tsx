import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import { useDocumentTitle } from '../hooks/useDocumentTitle';
import { buttonClass } from './Button';
import { EmptyState } from './EmptyState';

/** The page shown in place of a page that the user may not open. */
export function Forbidden() {
    const { t } = useTranslation();
    useDocumentTitle(t('page.forbidden'));
    return (
        <>
            <h1 className='text-2xl font-semibold tracking-tight'>{t('page.forbidden')}</h1>
            <div className='mt-6'>
                <EmptyState
                    icon='block'
                    action={
                        <Link to='/files' className={buttonClass('primary')}>
                            {t('notFound.back')}
                        </Link>
                    }
                >
                    {t('forbidden.description')}
                </EmptyState>
            </div>
        </>
    );
}
