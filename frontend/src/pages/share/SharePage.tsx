import { useTranslation } from 'react-i18next';
import { useLocation } from 'react-router';
import { useDocumentTitle } from '../../hooks/useDocumentTitle';
import { SwProbe } from '../../sw/SwProbe';

/** /s/:token: the download page of a shared file. */
export function SharePage() {
    const { t } = useTranslation();
    const { hash } = useLocation();
    useDocumentTitle(t('page.share'));
    return (
        <>
            <h1 className='text-2xl font-semibold tracking-tight'>{t('page.share')}</h1>
            {hash === '#sw-probe' && <SwProbe />}
        </>
    );
}
