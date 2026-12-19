import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import type { PublicShare } from '../../api/types';
import { fromBase64Url, type Bytes } from '../../crypto/bytes';
import { Disclosure } from '../../components/Disclosure';
import { E2EDownloadButton } from '../../components/E2EDownloadButton';
import { InlineAlert } from '../../components/InlineAlert';
import { Skeleton } from '../../components/Loading';
import { FocusCard } from '../../components/FocusCard';
import { CARD } from '../../components/styles';
import { LINK_KEY_EVENT, readLinkKey } from '../../e2e/linkKey';
import { openMeta, type OpenedMeta } from '../../e2e/names';
import { e2eCryptoAvailable, fetchCiphertext } from '../../e2e/save';
import { formatBytes } from '../../i18n/format';
import { e2eErrorMessage } from '../../lib/errors';
import { mimeCategory, typeIcon } from '../../lib/fileState';
import { ShareConditions } from './ShareConditions';

/** What E2E cannot protect, shown on the download page of an end-to-end file. */
export function E2ELimits() {
    const { t } = useTranslation();
    return (
        <div className='w-full text-left'>
            <Disclosure title={t('download.e2eLimitsTitle')}>
                <ul className='list-disc space-y-1 pl-5 text-sm text-muted'>
                    <li>{t('download.e2eLimitHistory')}</li>
                    <li>{t('download.e2eLimitDevice')}</li>
                    <li>{t('download.e2eLimitServer')}</li>
                </ul>
            </Disclosure>
        </div>
    );
}

/**
 * The name, type and size of an end-to-end file, opened in the page with
 * the file key that the address carried in #k= (kept in history.state, and
 * read again when a new #k= arrives without a reload), the button that
 * decrypts and saves it, and its conditions. Without Web Crypto in a secure
 * context, or without a valid key, it says why instead.
 */
export function E2EShareDetails({ share, onSaved }: { share: PublicShare; onSaved: () => void }) {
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

    const error = !available
        ? t('download.e2eHttp')
        : 'problem' in link
          ? t('e2e.error.linkKey')
          : state !== null && 'error' in state
            ? state.error
            : null;
    if (error !== null) {
        return (
            <FocusCard icon='lock' title={t('page.share')}>
                <InlineAlert tone='warning'>{error}</InlineAlert>
                {available && <E2ELimits />}
            </FocusCard>
        );
    }
    if (state === null || 'error' in state) {
        return (
            <div className={`p-10 ${CARD}`}>
                <h1 className='sr-only'>{t('page.share')}</h1>
                <Skeleton lines={4} />
            </div>
        );
    }
    const { meta, key } = state;
    return (
        <FocusCard
            icon={typeIcon(mimeCategory(meta.type))}
            title={meta.name}
            titleTestId='e2e-name'
            subtitle={formatBytes(meta.size, i18n.language)}
        >
            {share.downloads_remaining === 1 && <InlineAlert tone='warning'>{t('download.lastOne')}</InlineAlert>}
            <E2EDownloadButton
                size='lg'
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
            <ShareConditions share={share} />
            <p className='text-sm text-muted'>{t('download.e2eNote')}</p>
            <E2ELimits />
        </FocusCard>
    );
}
