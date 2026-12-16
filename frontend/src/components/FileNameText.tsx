import { useTranslation } from 'react-i18next';
import { useE2EMeta, type NamedE2EFile } from '../e2e/names';

/**
 * The name of a file. An end-to-end file shows the name opened from its
 * metadata envelope once this tab can open it, and a placeholder before.
 */
export function FileNameText({ file }: { file: NamedE2EFile & { name: string } }) {
    const { t } = useTranslation();
    const metaOf = useE2EMeta([file]);
    if (!file.e2e) {
        return <>{file.name}</>;
    }
    return <>{metaOf(file)?.name ?? t('files.encryptedName')}</>;
}
