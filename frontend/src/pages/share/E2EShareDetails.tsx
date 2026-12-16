import { useEffect, useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import type { PublicShare } from '../../api/types';
import { fromBase64Url, type Bytes } from '../../crypto/bytes';
import { E2EDownloadButton } from '../../components/E2EDownloadButton';
import { Icon } from '../../components/Icon';
import { InlineAlert } from '../../components/InlineAlert';
import { Skeleton } from '../../components/Loading';
import { LINK_KEY_EVENT, readLinkKey } from '../../e2e/linkKey';
import { openMeta, type OpenedMeta } from '../../e2e/names';
import { e2eCryptoAvailable, fetchCiphertext } from '../../e2e/save';
import { formatBytes } from '../../i18n/format';
import { e2eErrorMessage } from '../../lib/errors';
import { mimeCategory, typeIcon } from '../../lib/fileState';

/** What E2E cannot protect, shown on the download page of an end-to-end file. */
export function E2ELimits() {
    const { t } = useTranslation();
    return (
        <details className='rounded-md border border-line px-3 py-2 text-sm'>
            <summary className='cursor-pointer font-medium'>{t('download.e2eLimitsTitle')}</summary>
            <ul className='mt-2 list-disc space-y-1 pl-5 text-muted'>
                <li>{t('download.e2eLimitHistory')}</li>
                <li>{t('download.e2eLimitDevice')}</li>
                <li>{t('download.e2eLimitServer')}</li>
            </ul>
        </details>
    );
}

/**
 * The name, type and size of an end-to-end file, opened in the page with
 * the file key that the address carried in #k= (kept in history.state, and
 * read again when a new #k= arrives without a reload), and
 * the button that decrypts and saves it. Without Web Crypto in a secure
 * context, or without a valid key, it says why instead.
 */
export function E2EShareDetails({
    share,
    children,
    onSaved,
}: {
    share: PublicShare;
    /** The expiry and the downloads left, shown under the name. */
    children: ReactNode;
    onSaved: () => void;
}) {
    const { t, i18n } = useTranslation();
    const [link, setLink] = useState(() => readLinkKey(window.history));
    const [state, setState] = useState<{ key: Bytes; meta: OpenedMeta } | { error: string } | null>(null);
    const available = e2eCryptoAvailable();
    useEffect(() => {
        const reread = () => {
            setState(null);
            setLink(readLinkKey(window.history));
        };
        window.addEventListener(LINK_KEY_EVENT, reread);
        return () => window.removeEventListener(LINK_KEY_EVENT, reread);
    }, []);
    useEffect(() => {
        if (!available || 'problem' in link || share.e2e_header === null || share.e2e_meta === null) {
            return;
        }
        let stop = false;
        openMeta(link.key, share.e2e_header, share.e2e_meta).then(
            meta => !stop && setState({ key: link.key, meta }),
            e => !stop && setState({ error: e2eErrorMessage(t, e) })
        );
        return () => {
            stop = true;
        };
    }, [available, link, share.e2e_header, share.e2e_meta, t]);

    if (!available) {
        return <InlineAlert tone='warning'>{t('download.e2eHttp')}</InlineAlert>;
    }
    const error = 'problem' in link ? t('e2e.error.linkKey') : state !== null && 'error' in state ? state.error : null;
    if (error !== null) {
        return (
            <div className='space-y-4'>
                <InlineAlert tone='warning'>{error}</InlineAlert>
                <E2ELimits />
            </div>
        );
    }
    if (state === null || 'error' in state) {
        return <Skeleton lines={3} />;
    }
    const { meta, key } = state;
    return (
        <div className='space-y-5'>
            <div className='flex items-start gap-3'>
                <Icon name={typeIcon(mimeCategory(meta.type))} className='text-4xl text-muted' />
                <div className='min-w-0'>
                    <p className='text-lg font-semibold break-all' dir='auto' data-testid='e2e-name'>
                        {meta.name}
                    </p>
                    <p className='text-sm text-muted'>{formatBytes(meta.size, i18n.language)}</p>
                </div>
            </div>
            {children}
            <E2EDownloadButton
                save={{
                    name: meta.name,
                    plainSize: meta.size,
                    cipherSize: share.size,
                    header: fromBase64Url(share.e2e_header ?? ''),
                    fileKey: key,
                    fetchCiphertext: signal => fetchCiphertext(share.download_url, { signal }),
                    blobMax: share.e2e_blob_max_bytes,
                }}
                onSaved={onSaved}
            />
            <p className='text-xs text-muted'>{t('download.e2eNote')}</p>
            <E2ELimits />
        </div>
    );
}
