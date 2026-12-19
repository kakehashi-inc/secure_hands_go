import { useId, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { api } from '../../api/client';
import { invalidate } from '../../api/query';
import type { FileItem, Hotlink } from '../../api/types';
import { Button } from '../../components/Button';
import { CopyInput } from '../../components/CopyField';
import { FieldRow } from '../../components/FieldRow';
import { InlineAlert } from '../../components/InlineAlert';
import { useToast } from '../../components/Toast';
import { errorMessage } from '../../lib/errors';
import { hotlinkCause } from '../../lib/fileState';

/**
 * The hotlink of a file: its URL with the new URL and the deletion, the
 * button that creates it, or why the file cannot have one.
 */
export function HotlinkRow({
    file,
    enabled,
    canManage,
    onDelete,
}: {
    file: FileItem;
    /** The site allows hotlinks. */
    enabled: boolean;
    canManage: boolean;
    /** Asks for the confirmation of the deletion. */
    onDelete: () => void;
}) {
    const { t } = useTranslation();
    const toast = useToast();
    const id = useId();
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState<unknown>(null);
    const cause = hotlinkCause(file);

    const run = async (fn: () => Promise<unknown>, done: string) => {
        setBusy(true);
        setError(null);
        try {
            await fn();
            invalidate('files');
            toast.success(done);
        } catch (e) {
            setError(e);
        } finally {
            setBusy(false);
        }
    };
    const create = () => run(() => api<Hotlink>(`/files/${file.id}/hotlink`, { method: 'POST' }), t('hotlink.created'));
    const renew = () =>
        run(
            () => api(`/files/${file.id}/regenerate-links`, { method: 'POST', body: { share: false, hotlink: true } }),
            t('hotlink.regenerated')
        );

    const url = file.hotlink_url;
    return (
        <FieldRow label={t('files.badges.hotlink')} htmlFor={url !== null ? id : undefined}>
            <div className='space-y-2'>
                {url !== null ? (
                    <CopyInput id={id} value={url}>
                        {canManage && (
                            <>
                                <Button icon='autorenew' busy={busy} onClick={() => void renew()}>
                                    {t('hotlink.regenerate')}
                                </Button>
                                <Button variant='danger' icon='link_off' onClick={onDelete}>
                                    {t('hotlink.delete')}
                                </Button>
                            </>
                        )}
                    </CopyInput>
                ) : (
                    enabled &&
                    cause === null && (
                        <Button icon='add_link' busy={busy} onClick={() => void create()}>
                            {t('share.createHotlink')}
                        </Button>
                    )
                )}
                {!enabled ? (
                    <p className='text-sm text-muted sm:py-2.5'>{t('hotlink.disabled')}</p>
                ) : (
                    url === null &&
                    cause !== null && <p className='text-sm text-muted sm:py-2.5'>{t(`hotlink.cause.${cause}`)}</p>
                )}
                {(url !== null || cause === null) && <p className='text-sm text-muted'>{t('hotlink.description')}</p>}
                {error !== null && (
                    <InlineAlert tone='danger' live>
                        {errorMessage(t, error)}
                    </InlineAlert>
                )}
            </div>
        </FieldRow>
    );
}
