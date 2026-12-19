import { useTranslation } from 'react-i18next';
import { apiURL } from '../api/client';
import type { OpenedFile } from '../e2e/openedFile';
import { e2eCryptoAvailable, fetchCiphertext } from '../e2e/save';
import { Button, type ButtonVariant } from './Button';
import { DEFAULT_BLOB_MAX, E2EDownloadButton } from './E2EDownloadButton';
import { InlineAlert } from './InlineAlert';
import { Skeleton } from './Loading';

/**
 * The end-to-end part of a file detail: the button that decrypts and saves
 * a file that is open in this tab, or why the file cannot be opened here
 * (with a button that asks to unlock the user key when it is only locked).
 */
export function E2EFilePanel({
    file,
    opened,
    blobMax = DEFAULT_BLOB_MAX,
    canDownload = true,
    variant,
    onUnlock,
}: {
    file: { id: number; size: number };
    opened: OpenedFile;
    /** The largest file saved through a Blob. */
    blobMax?: number;
    canDownload?: boolean;
    /** The look of the download button. */
    variant?: ButtonVariant;
    /** Asks the user to unlock the E2E key. */
    onUnlock: () => void;
}) {
    const { t } = useTranslation();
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
    if (!canDownload) {
        return null;
    }
    const { meta } = opened;
    return (
        <E2EDownloadButton
            variant={variant}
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
    );
}
