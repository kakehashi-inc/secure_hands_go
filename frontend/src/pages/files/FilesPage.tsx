import { useTranslation } from 'react-i18next';
import { useDocumentTitle } from '../../hooks/useDocumentTitle';

/** /files: the files of the user. */
export function FilesPage() {
    const { t } = useTranslation();
    useDocumentTitle(t('page.files'));
    return <h1 className='text-2xl font-semibold tracking-tight'>{t('page.files')}</h1>;
}
