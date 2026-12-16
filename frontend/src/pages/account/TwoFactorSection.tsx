import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { api } from '../../api/client';
import { invalidate } from '../../api/query';
import type { RecoveryCodes } from '../../api/types';
import { Badge } from '../../components/Badge';
import { Button } from '../../components/Button';
import { ConfirmDialog } from '../../components/ConfirmDialog';
import { InlineAlert } from '../../components/InlineAlert';
import { Section } from '../../components/PageHeader';
import { RecoveryCodesDialog } from '../../components/RecoveryCodesDialog';
import { useToast } from '../../components/Toast';
import { TwoFactorEnrollment } from '../../components/TwoFactorEnrollment';
import { recoveryCodesLow } from '../../lib/twoFactor';
import { useMe } from '../../session/session';

/**
 * Two-factor authentication of the signed-in user: its state, turning it
 * on, the number of unused recovery codes with new ones on request, and
 * turning it off while the policy does not require it.
 */
export function TwoFactorSection() {
    const { t } = useTranslation();
    const toast = useToast();
    const me = useMe();
    const [confirmRegenerate, setConfirmRegenerate] = useState(false);
    const [confirmDisable, setConfirmDisable] = useState(false);
    // The recovery codes on display, and whether they come with turning it
    // on. They are kept here rather than in the enrollment, which this
    // section replaces as soon as me reports two-factor authentication on.
    const [shown, setShown] = useState<{ codes: string[]; enabled: boolean } | null>(null);
    const low = recoveryCodesLow(me);
    return (
        <Section
            title={
                <span className='flex flex-wrap items-center gap-2'>
                    {t('twoFactor.title')}
                    <Badge tone={me.totp_enabled ? 'success' : 'neutral'}>
                        {me.totp_enabled ? t('twoFactor.statusOn') : t('twoFactor.statusOff')}
                    </Badge>
                    {me.totp_required && <Badge tone='info'>{t('twoFactor.required')}</Badge>}
                </span>
            }
            description={t('twoFactor.description')}
            actions={
                me.totp_enabled ? (
                    <>
                        <Button size='sm' icon='autorenew' onClick={() => setConfirmRegenerate(true)}>
                            {t('twoFactor.regenerate')}
                        </Button>
                        {!me.totp_required && (
                            <Button size='sm' variant='danger' onClick={() => setConfirmDisable(true)}>
                                {t('twoFactor.disable')}
                            </Button>
                        )}
                    </>
                ) : undefined
            }
        >
            {me.totp_enabled ? (
                <>
                    <p className='text-sm' data-testid='recovery-codes-remaining'>
                        {t('twoFactor.recoveryRemaining', { remaining: me.recovery_codes_remaining })}
                    </p>
                    {low && <InlineAlert tone='warning'>{t('twoFactor.recoveryLow')}</InlineAlert>}
                    {me.totp_required && <p className='text-sm text-muted'>{t('twoFactor.requiredDescription')}</p>}
                </>
            ) : (
                <TwoFactorEnrollment onEnabled={codes => setShown({ codes, enabled: true })} />
            )}
            <ConfirmDialog
                open={confirmRegenerate}
                title={t('twoFactor.regenerate')}
                confirmLabel={t('twoFactor.regenerate')}
                onClose={() => setConfirmRegenerate(false)}
                onConfirm={async () => {
                    const res = await api<RecoveryCodes>('/me/totp/recovery-codes', { method: 'POST', body: {} });
                    setShown({ codes: res.recovery_codes, enabled: false });
                    invalidate('me');
                }}
            >
                {t('twoFactor.regenerateConfirm')}
            </ConfirmDialog>
            <ConfirmDialog
                open={confirmDisable}
                title={t('twoFactor.disableTitle')}
                confirmLabel={t('twoFactor.disable')}
                danger
                onClose={() => setConfirmDisable(false)}
                onConfirm={async () => {
                    await api('/me/totp/disable', { method: 'POST', body: {} });
                    invalidate('me');
                    toast.success(t('twoFactor.disabled'));
                }}
            >
                {t('twoFactor.disableConfirm')}
            </ConfirmDialog>
            <RecoveryCodesDialog
                codes={shown?.codes ?? null}
                onDone={() => {
                    if (shown?.enabled === true) {
                        toast.success(t('twoFactor.enabled'));
                    }
                    setShown(null);
                    invalidate('me');
                }}
            />
        </Section>
    );
}
