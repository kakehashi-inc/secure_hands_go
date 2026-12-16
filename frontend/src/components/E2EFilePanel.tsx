import { useTranslation } from 'react-i18next';
import { apiURL } from '../api/client';
import type { OpenedFile } from '../e2e/openedFile';
import { e2eCryptoAvailable, fetchCiphertext } from '../e2e/save';
import { formatBytes } from '../i18n/format';
import { mimeCategory, typeIcon } from '../lib/fileState';
import { Button } from './Button';
import { DEFAULT_BLOB_MAX, E2EDownloadButton } from './E2EDownloadButton';
import { Icon } from './Icon';
import { InlineAlert } from './InlineAlert';
import { Skeleton } from './Loading';

/**
 * The end-to-end part of a file detail: the name, type and size opened in
 * this tab and the button that decrypts and saves the file, or why the file
 * cannot be opened here (with a button that asks to unlock the user key
 * when it is only locked).
 */
export function E2EFilePanel({
    file,
    opened,
    blobMax = DEFAULT_BLOB_MAX,
    canDownload = true,
    onUnlock,
}: {
    file: { id: number; size: number };
    opened: OpenedFile;
    /** The largest file saved through a Blob. */
    blobMax?: number;
    canDownload?: boolean;
    /** Asks the user to unlock the E2E key. */
    onUnlock: () => void;
}) {
    const { t, i18n } = useTranslation();
    if (!e2eCryptoAvailable()) {
        return <InlineAlert tone='warning'>{t('e2e.httpUnavailable')}</InlineAlert>;
    }
    if (opened.status === 'loading') {
        return <Skeleton lines={2} />;
    }
    if (opened.status === 'problem') {
        if (opened.problem === 'locked') {
            return (
                <div className='space-y-2'>
                    <InlineAlert tone='info'>{t('e2e.file.locked')}</InlineAlert>
                    <Button icon='lock_open' onClick={onUnlock}>
                        {t('e2e.file.unlock')}
                    </Button>
                </div>
            );
        }
        return (
            <InlineAlert tone='warning'>
                {opened.problem === 'damaged' ? t('e2e.error.damaged') : t(`e2e.file.${opened.problem}`)}
            </InlineAlert>
        );
    }
    const { meta } = opened;
    return (
        <div className='space-y-3'>
            <div className='flex items-start gap-3'>
                <Icon name={typeIcon(mimeCategory(meta.type))} className='text-3xl text-muted' />
                <div className='min-w-0 text-sm'>
                    <p className='font-medium break-all' dir='auto' data-testid='e2e-name'>
                        {meta.name}
                    </p>
                    <p className='text-muted'>
                        {meta.type} / {formatBytes(meta.size, i18n.language)}
                    </p>
                </div>
            </div>
            {canDownload && (
                <E2EDownloadButton
                    size='sm'
                    save={{
                        name: meta.name,
                        plainSize: meta.size,
                        cipherSize: file.size,
                        header: opened.header,
                        fileKey: opened.key,
                        fetchCiphertext: signal => fetchCiphertext(apiURL(`/files/${file.id}/content`), { signal }),
                        blobMax,
                    }}
                />
            )}
        </div>
    );
}
