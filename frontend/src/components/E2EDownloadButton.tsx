import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
    BlobTooLarge,
    browserSaveEnv,
    chooseSaveMethod,
    pickSaveFile,
    saveDecrypted,
    saveToFile,
    sizeMatches,
    type E2ESave,
} from '../e2e/save';
import { formatBytes } from '../i18n/format';
import { e2eErrorMessage } from '../lib/errors';
import { Button, type ButtonSize, type ButtonVariant } from './Button';
import { InlineAlert } from './InlineAlert';
import { ProgressBar } from './ProgressBar';

/** The default of e2e.blob_fallback_max_bytes: the largest file saved through a Blob where the site does not say. */
export const DEFAULT_BLOB_MAX = 500 * 1024 * 1024;

/** Reports whether e is the abort of a picker or a transfer by the user. */
function isAbort(e: unknown): boolean {
    return e instanceof DOMException && e.name === 'AbortError';
}

/**
 * The button that downloads an end-to-end file, decrypts it in the page and
 * saves it (File System Access, the download Service Worker or a Blob, in
 * that order of preference). When the size in the metadata envelope does
 * not give the ciphertext size of the server, and where only a Blob can
 * save the file and it is larger than the Blob limit, the button is
 * disabled with the reason before anything starts.
 */
export function E2EDownloadButton({
    save,
    variant = 'primary',
    size = 'md',
    onSaved,
}: {
    save: Omit<E2ESave, 'onProgress'>;
    variant?: ButtonVariant;
    size?: ButtonSize;
    /** Called after the file was saved. */
    onSaved?: () => void;
}) {
    const { t, i18n } = useTranslation();
    const [env] = useState(browserSaveEnv);
    const method = chooseSaveMethod(env);
    const [progress, setProgress] = useState<number | null>(null);
    const [error, setError] = useState<string | null>(null);
    const [done, setDone] = useState(false);
    const damaged = !sizeMatches(save);
    const tooLarge = !damaged && method === 'blob' && save.plainSize > save.blobMax;
    const limit = formatBytes(save.blobMax, i18n.language);

    const run = async () => {
        setError(null);
        setDone(false);
        const controller = new AbortController();
        const s: E2ESave = { ...save, onProgress: n => setProgress(n) };
        try {
            if (method === 'fileSystem') {
                const handle = await pickSaveFile(save.name);
                setProgress(0);
                await saveToFile(s, handle, controller.signal);
            } else {
                setProgress(0);
                await saveDecrypted(s, method, controller.signal);
            }
            setDone(true);
            onSaved?.();
        } catch (e) {
            if (!isAbort(e)) {
                setError(e instanceof BlobTooLarge ? t('download.e2eTooLarge', { limit }) : e2eErrorMessage(t, e));
            }
        } finally {
            setProgress(null);
        }
    };

    return (
        <div className='space-y-3'>
            <Button
                variant={variant}
                size={size}
                icon='download'
                disabled={damaged || tooLarge}
                busy={progress !== null}
                onClick={() => void run()}
                data-testid='e2e-download'
            >
                {t('download.e2eButton')}
            </Button>
            {damaged && <InlineAlert tone='danger'>{t('e2e.error.damaged')}</InlineAlert>}
            {tooLarge && <InlineAlert tone='warning'>{t('download.e2eTooLarge', { limit })}</InlineAlert>}
            {!damaged && !tooLarge && env.support.appleMobile && (
                <p className='text-sm text-muted'>{t('download.e2eAppleNote', { limit })}</p>
            )}
            {progress !== null && (
                <ProgressBar value={progress} max={Math.max(save.plainSize, 1)} label={t('download.e2eProgress')} />
            )}
            {done && (
                <p role='status' className='text-base font-medium text-success'>
                    {t('download.e2eSaved')}
                </p>
            )}
            {error !== null && (
                <InlineAlert tone='danger' live>
                    {error}
                </InlineAlert>
            )}
        </div>
    );
}
