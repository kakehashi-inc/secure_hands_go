import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import { useDocumentTitle } from '../../hooks/useDocumentTitle';

/** Every path that no page matches. */
export function NotFoundPage() {
    const { t } = useTranslation();
    useDocumentTitle(t('page.notFound'));
    return (
        <>
            <h1 className='text-2xl font-semibold tracking-tight'>{t('page.notFound')}</h1>
            <p className='mt-3 text-sm leading-relaxed text-muted'>{t('notFound.description')}</p>
            <p className='mt-6'>
                <Link
                    to='/files'
                    className='inline-flex items-center rounded-md bg-accent px-4 py-2 text-sm font-medium text-accent-contrast transition-colors hover:bg-accent-hover focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent'
                >
                    {t('notFound.back')}
                </Link>
            </p>
        </>
    );
}
