import { useEffect } from 'react';
import { useTranslation } from 'react-i18next';
import { SITE_NAME } from '../site';

/** Sets the title of the document to "<page> - <site name>" while mounted. */
export function useDocumentTitle(page: string): void {
    const { t } = useTranslation();
    const title = t('app.documentTitle', { page, siteName: SITE_NAME });
    useEffect(() => {
        document.title = title;
    }, [title]);
}
