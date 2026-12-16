import { useId, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { api } from '../api/client';
import { invalidate } from '../api/query';
import { useSystemConfig } from '../api/system';
import type { FileItem, Hotlink } from '../api/types';
import { formatDetailDateTime } from '../i18n/format';
import { errorMessage } from '../lib/errors';
import { fileRights } from '../lib/fileRights';
import { fileStem, hotlinkCause } from '../lib/fileState';
import { linkWithKey } from '../e2e/linkKey';
import { mailtoHref, type LinkKind } from '../lib/share';
import { useMe } from '../session/session';
import { SITE_NAME } from '../site';
import { Button, buttonClass } from './Button';
import { Dialog } from './Dialog';
import { RadioGroup } from './Field';
import { Icon } from './Icon';
import { InlineAlert } from './InlineAlert';
import { QrCode, saveQrImage } from './QrCode';
import { INPUT } from './styles';

/** Reports whether the browser can share url with another app. */
function canShareUrl(url: string): boolean {
    try {
        return typeof navigator.canShare === 'function' && navigator.canShare({ url });
    } catch {
        return false;
    }
}

/** The decrypted name and the file key of an end-to-end file to share. */
export interface ShareE2E {
    name: string;
    /** The #k= value of the link. */
    linkKey: string;
    /** The link cannot be shown again after the dialog closes. */
    once: boolean;
}

/**
 * The share dialog of a file: its download page, direct download and
 * hotlink, with copying, a QR code, sharing with another app and a mail;
 * a user who may change the file creates its hotlink here. The password
 * of the file is never part of what it shares. An end-to-end file shares
 * its download page with the file key in #k= only.
 */
export function ShareDialog({ file, e2e, onClose }: { file: FileItem; e2e?: ShareE2E; onClose: () => void }) {
    const { t, i18n } = useTranslation();
    const me = useMe();
    const config = useSystemConfig();
    const urlId = useId();
    const [kind, setKind] = useState<LinkKind>('page');
    const [hotlinkUrl, setHotlinkUrl] = useState<string | null>(file.hotlink_url);
    const [copy, setCopy] = useState<'idle' | 'copied' | 'failed'>('idle');
    const [qr, setQr] = useState(false);
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState<unknown>(null);

    const name = e2e?.name ?? file.name;
    const urls: Record<LinkKind, string | null> = {
        page: e2e !== undefined && file.share_url !== null ? linkWithKey(file.share_url, e2e.linkKey) : file.share_url,
        direct: e2e === undefined ? file.direct_url : null,
        hotlink: e2e === undefined ? hotlinkUrl : null,
    };
    const url = urls[kind] ?? file.share_url ?? '';
    const canHotlink =
        e2e === undefined &&
        hotlinkUrl === null &&
        config.data?.features.hotlinks !== false &&
        hotlinkCause(file) === null &&
        fileRights(me, file).manage;

    const options: { value: LinkKind; label: string }[] = [
        { value: 'page', label: t('share.kind.page') },
        ...(urls.direct !== null ? [{ value: 'direct' as const, label: t('share.kind.direct') }] : []),
        ...(urls.hotlink !== null ? [{ value: 'hotlink' as const, label: t('share.kind.hotlink') }] : []),
    ];

    const doCopy = () => {
        navigator.clipboard.writeText(url).then(
            () => setCopy('copied'),
            () => setCopy('failed')
        );
    };

    const createHotlink = async () => {
        setBusy(true);
        setError(null);
        try {
            const h = await api<Hotlink>(`/files/${file.id}/hotlink`, { method: 'POST' });
            setHotlinkUrl(h.hotlink_url);
            setKind('hotlink');
            invalidate('files');
        } catch (e) {
            setError(e);
        } finally {
            setBusy(false);
        }
    };

    const mailBody = [
        t('share.mailIntro', { name: me.display_name }),
        '',
        url,
        ...(file.expires_at !== null
            ? ['', t('share.mailExpiry', { date: formatDetailDateTime(file.expires_at, i18n.language, me.timezone) })]
            : []),
        ...(file.has_password ? ['', t('share.mailPassword')] : []),
    ];
    const mailto = mailtoHref(t('share.mailSubject', { site: SITE_NAME, name }), mailBody);

    return (
        <Dialog open title={t('share.title', { name })} onClose={onClose} wide>
            {e2e !== undefined && (
                <InlineAlert tone={e2e.once ? 'warning' : 'info'}>
                    {e2e.once ? `${t('share.e2eKey')} ${t('share.e2eOnce')}` : t('share.e2eKey')}
                </InlineAlert>
            )}
            {options.length > 1 && (
                <RadioGroup<LinkKind>
                    legend={t('share.kindLegend')}
                    name='share-kind'
                    inline
                    value={kind}
                    options={options}
                    onChange={v => {
                        setKind(v);
                        setCopy('idle');
                    }}
                />
            )}
            <div>
                <label htmlFor={urlId} className='mb-1 block text-sm font-medium'>
                    {t('share.url')}
                </label>
                <div className='flex gap-2'>
                    <input
                        id={urlId}
                        readOnly
                        value={url}
                        dir='ltr'
                        className={`${INPUT} font-mono`}
                        onFocus={e => e.currentTarget.select()}
                        spellCheck={false}
                    />
                    <Button variant='primary' icon='content_copy' onClick={doCopy}>
                        {t('common.copy')}
                    </Button>
                </div>
                <p role='status' className='mt-1 min-h-4 text-xs text-muted'>
                    {copy === 'copied' ? t('common.copied') : copy === 'failed' ? t('common.copyFailed') : ''}
                </p>
            </div>
            {file.has_password && <InlineAlert tone='warning'>{t('share.passwordNote')}</InlineAlert>}
            <div className='flex flex-wrap gap-2'>
                <Button icon='qr_code_2' aria-expanded={qr} onClick={() => setQr(q => !q)}>
                    {t('share.qr')}
                </Button>
                {canShareUrl(url) && (
                    <Button
                        icon='ios_share'
                        onClick={() => {
                            navigator.share({ title: name, url }).catch(() => {});
                        }}
                    >
                        {t('share.otherApps')}
                    </Button>
                )}
                <a href={mailto} className={buttonClass('secondary')}>
                    <Icon name='mail' className='text-lg' />
                    {t('share.mail')}
                </a>
                {canHotlink && (
                    <Button icon='image' busy={busy} onClick={() => void createHotlink()}>
                        {t('share.createHotlink')}
                    </Button>
                )}
            </div>
            {qr && url !== '' && (
                <div className='flex flex-col items-center gap-3 rounded-md border border-line p-4'>
                    <QrCode text={url} label={t('share.qrLabel', { name })} />
                    <Button size='sm' icon='download' onClick={() => void saveQrImage(url, `qr-${fileStem(name)}.png`)}>
                        {t('share.saveQr')}
                    </Button>
                </div>
            )}
            {error !== null && (
                <InlineAlert tone='danger' live>
                    {errorMessage(t, error)}
                </InlineAlert>
            )}
        </Dialog>
    );
}
