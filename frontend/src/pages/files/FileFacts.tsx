import { useTranslation } from 'react-i18next';
import type { FileItem } from '../../api/types';
import { Info } from '../../components/InfoList';
import type { OpenedFile } from '../../e2e/openedFile';
import { formatBytes, formatNumber } from '../../i18n/format';
import { fileEncryption, mimeCategory } from '../../lib/fileState';

/**
 * The size, type, encryption and downloads of a file, as facts of an
 * InfoList. The size and type of an end-to-end file are those of its
 * content while it is open.
 */
export function FileFacts({ file, opened }: { file: FileItem; opened: OpenedFile }) {
    const { t, i18n } = useTranslation();
    const meta = opened.status === 'open' ? opened.meta : null;
    const category = meta === null ? file.type_category : mimeCategory(meta.type);
    return (
        <>
            <Info label={t('files.columns.size')}>{formatBytes(meta?.size ?? file.size, i18n.language)}</Info>
            <Info label={t('detail.type')}>
                {t(`files.types.${category}`)}{' '}
                <span className='text-muted'>({meta === null ? file.content_type : meta.type})</span>
            </Info>
            <Info label={t('filters.encryption')}>{t(`filters.encryptions.${fileEncryption(file)}`)}</Info>
            <Info label={t('detail.downloadCount')}>{formatNumber(file.download_count, i18n.language)}</Info>
        </>
    );
}
