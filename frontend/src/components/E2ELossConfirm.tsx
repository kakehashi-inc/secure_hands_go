import { useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { isApiError } from '../api/client';
import { formatNumber } from '../i18n/format';
import { ConfirmDialog } from './ConfirmDialog';

/** The end-to-end files that an operation would leave nobody able to open. */
export interface E2ELoss {
    files: number;
    receivedFiles: number;
}

/** Returns the counts of a 409 state_conflict with reason e2e_loss_not_accepted, or null for any other error. */
export function e2eLossOf(err: unknown): E2ELoss | null {
    if (!isApiError(err, 'state_conflict') || err.params.reason !== 'e2e_loss_not_accepted') {
        return null;
    }
    return { files: err.params.files ?? 0, receivedFiles: err.params.received_files ?? 0 };
}

/**
 * Returns run, which runs an operation without accept_e2e_loss and, when
 * the server answers that end-to-end files would no longer open, shows how
 * many and runs it again with accept_e2e_loss once the user confirms.
 * run resolves true when the operation was done and false when the user
 * declined; other errors are thrown.
 */
export function useE2ELossConfirm(): {
    run: (call: (acceptLoss: boolean) => Promise<unknown>) => Promise<boolean>;
    dialog: ReactNode;
} {
    const { t, i18n } = useTranslation();
    const [pending, setPending] = useState<{ loss: E2ELoss; resolve: (ok: boolean) => void } | null>(null);
    const run = async (call: (acceptLoss: boolean) => Promise<unknown>) => {
        try {
            await call(false);
            return true;
        } catch (e) {
            const loss = e2eLossOf(e);
            if (loss === null) {
                throw e;
            }
            const ok = await new Promise<boolean>(resolve => setPending({ loss, resolve }));
            if (ok) {
                await call(true);
            }
            return ok;
        }
    };
    const lang = i18n.language;
    const dialog = (
        <ConfirmDialog
            open={pending !== null}
            title={t('e2eLoss.title')}
            confirmLabel={t('e2eLoss.confirm')}
            danger
            onClose={() => {
                pending?.resolve(false);
                setPending(null);
            }}
            onConfirm={async () => {
                pending?.resolve(true);
                setPending(null);
            }}
        >
            {t('e2eLoss.body', {
                files: formatNumber(pending?.loss.files ?? 0, lang),
                received: formatNumber(pending?.loss.receivedFiles ?? 0, lang),
            })}
        </ConfirmDialog>
    );
    return { run, dialog };
}
