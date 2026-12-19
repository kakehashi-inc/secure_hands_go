import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { api } from '../../api/client';
import { invalidate } from '../../api/query';
import type { RecoveryCodes } from '../../api/types';
import { Badge } from '../../components/Badge';
import { Button } from '../../components/Button';
import { ConfirmDialog } from '../../components/ConfirmDialog';
import { Dialog } from '../../components/Dialog';
import { FieldRow } from '../../components/FieldRow';
import { InlineAlert } from '../../components/InlineAlert';
import { RecoveryCodesDialog } from '../../components/RecoveryCodesDialog';
import { useToast } from '../../components/Toast';
import { TwoFactorEnrollment } from '../../components/TwoFactorEnrollment';
import { CONTROL_HEIGHT } from '../../components/styles';
import { recoveryCodesLow } from '../../lib/twoFactor';
import { useMe } from '../../session/session';

/**
 * Two-factor authentication of the signed-in user: its state, and in a
 * dialog turning it on, the number of unused recovery codes with new ones
 * on request, and turning it off while the policy does not require it.
 */
export function TwoFactorRow() {
    const { t } = useTranslation();
    const toast = useToast();
    const me = useMe();
    const [open, setOpen] = useState(false);
    const [confirmRegenerate, setConfirmRegenerate] = useState(false);
    const [confirmDisable, setConfirmDisable] = useState(false);
    // The recovery codes on display, and whether they come with turning it
    // on. They are kept here rather than in the enrollment, which goes away
    // as soon as me reports two-factor authentication on.
    const [shown, setShown] = useState<{ codes: string[]; enabled: boolean } | null>(null);
    const low = recoveryCodesLow(me);
    const show = (codes: string[], enabled: boolean) => {
        setOpen(false);
        setShown({ codes, enabled });
    };
    return (
        <FieldRow label={t('twoFactor.title')}>
            <div className={`flex ${CONTROL_HEIGHT} flex-wrap items-center justify-between gap-x-4 gap-y-1`}>
                <span className='flex flex-wrap items-center gap-2'>
                    {me.totp_enabled ? t('twoFactor.statusOn') : t('twoFactor.statusOff')}
                    {me.totp_required && <Badge tone='info'>{t('twoFactor.required')}</Badge>}
                </span>
                <Button size='sm' onClick={() => setOpen(true)}>
                    {t('twoFactor.open')}
                </Button>
            </div>
            {low && <p className='text-sm font-medium text-warning'>{t('twoFactor.recoveryLow')}</p>}
            <Dialog
                open={open && !confirmRegenerate && !confirmDisable}
                title={t('twoFactor.title')}
                onClose={() => setOpen(false)}
            >
                <p className='text-base'>{t('twoFactor.description')}</p>
                {me.totp_enabled ? (
                    <>
                        <p className='text-base' data-testid='recovery-codes-remaining'>
                            {t('twoFactor.recoveryRemaining', { remaining: me.recovery_codes_remaining })}
                        </p>
                        {low && <InlineAlert tone='warning'>{t('twoFactor.recoveryLow')}</InlineAlert>}
                        {me.totp_required && <p className='text-sm text-muted'>{t('twoFactor.requiredDescription')}</p>}
                        <div className='flex flex-wrap gap-2'>
                            <Button onClick={() => setConfirmRegenerate(true)}>{t('twoFactor.regenerate')}</Button>
                            {!me.totp_required && (
                                <Button variant='danger' onClick={() => setConfirmDisable(true)}>
                                    {t('twoFactor.disable')}
                                </Button>
                            )}
                        </div>
                    </>
                ) : (
                    <TwoFactorEnrollment onEnabled={codes => show(codes, true)} onCancel={() => setOpen(false)} />
                )}
            </Dialog>
            <ConfirmDialog
                open={confirmRegenerate}
                title={t('twoFactor.regenerate')}
                confirmLabel={t('twoFactor.regenerate')}
                onClose={() => setConfirmRegenerate(false)}
                onConfirm={async () => {
                    const res = await api<RecoveryCodes>('/me/totp/recovery-codes', { method: 'POST', body: {} });
                    show(res.recovery_codes, false);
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
                    setOpen(false);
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
        </FieldRow>
    );
}
