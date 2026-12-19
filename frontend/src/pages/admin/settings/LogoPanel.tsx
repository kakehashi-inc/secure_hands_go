import { useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { api, isApiError } from '../../../api/client';
import { invalidate } from '../../../api/query';
import { useSystemConfig } from '../../../api/system';
import { Button } from '../../../components/Button';
import { ConfirmDialog } from '../../../components/ConfirmDialog';
import { InlineAlert } from '../../../components/InlineAlert';
import { Section } from '../../../components/PageHeader';
import { SiteLogo } from '../../../components/SiteLogo';
import { useToast } from '../../../components/Toast';
import { errorMessage } from '../../../lib/errors';
import { LOGO_TYPES, logoProblem } from '../../../lib/logo';

/**
 * The logo of the site: the current logo as the header shows it, or the
 * note that the site name is shown; choosing a PNG or WebP image up to
 * 512 KiB uploads it at once (PUT /settings/logo), and removing it asks
 * first (DELETE /settings/logo).
 */
export function LogoPanel() {
    const { t } = useTranslation();
    const toast = useToast();
    const { data: config } = useSystemConfig();
    const fileRef = useRef<HTMLInputElement>(null);
    const [error, setError] = useState<string | null>(null);
    const [busy, setBusy] = useState(false);
    const [removing, setRemoving] = useState(false);

    const upload = async (file: File) => {
        setError(null);
        const problem = logoProblem(file);
        if (problem !== null) {
            setError(problem === 'type' ? t('adminSettings.logo.wrongType') : t('adminSettings.logo.tooLarge'));
            return;
        }
        setBusy(true);
        try {
            await api('/settings/logo', { method: 'PUT', rawBody: file, contentType: file.type });
            invalidate('system/config');
            toast.success(t('adminSettings.logo.saved'));
        } catch (err) {
            setError(
                isApiError(err, 'validation_failed')
                    ? t('adminSettings.logo.unreadable')
                    : isApiError(err, 'payload_too_large')
                      ? t('adminSettings.logo.tooLarge')
                      : errorMessage(t, err)
            );
        } finally {
            setBusy(false);
            if (fileRef.current !== null) {
                fileRef.current.value = '';
            }
        }
    };

    const logoUrl = config?.logo_url ?? null;
    return (
        <Section title={t('adminSettings.logo.title')} description={t('adminSettings.logo.description')}>
            <input
                ref={fileRef}
                type='file'
                accept={LOGO_TYPES.join(',')}
                className='sr-only'
                tabIndex={-1}
                aria-hidden='true'
                onChange={e => {
                    const file = e.currentTarget.files?.[0];
                    if (file !== undefined) {
                        void upload(file);
                    }
                }}
            />
            <div className='flex flex-wrap items-center gap-3'>
                <div className='flex min-h-14 min-w-0 flex-1 basis-60 items-center rounded-md bg-subtle px-4 py-2'>
                    {config === undefined ? null : logoUrl === null ? (
                        <p className='text-muted'>{t('adminSettings.logo.none')}</p>
                    ) : (
                        <SiteLogo name={config.site_name} logoUrl={logoUrl} size='header' />
                    )}
                </div>
                <Button icon='image' busy={busy} onClick={() => fileRef.current?.click()}>
                    {logoUrl === null ? t('adminSettings.logo.choose') : t('adminSettings.logo.replace')}
                </Button>
                {logoUrl !== null && (
                    <Button variant='danger' onClick={() => setRemoving(true)}>
                        {t('adminSettings.logo.remove')}
                    </Button>
                )}
            </div>
            {error !== null && (
                <InlineAlert tone='danger' live>
                    {error}
                </InlineAlert>
            )}
            <ConfirmDialog
                open={removing}
                title={t('adminSettings.logo.removeTitle')}
                confirmLabel={t('adminSettings.logo.remove')}
                danger
                onClose={() => setRemoving(false)}
                onConfirm={async () => {
                    await api('/settings/logo', { method: 'DELETE' });
                    invalidate('system/config');
                    toast.success(t('adminSettings.logo.removed'));
                }}
            >
                {t('adminSettings.logo.removeConfirm')}
            </ConfirmDialog>
        </Section>
    );
}
