import { useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { errorMessage } from '../lib/errors';
import { Button } from './Button';
import { Dialog } from './Dialog';
import { InlineAlert } from './InlineAlert';

export interface ConfirmDialogProps {
    open: boolean;
    title: ReactNode;
    children: ReactNode;
    confirmLabel: string;
    danger?: boolean;
    /** Runs the operation; the dialog closes when it resolves and shows the error when it fails. */
    onConfirm: () => Promise<void>;
    onClose: () => void;
}

/** Asks before an operation and runs it. */
export function ConfirmDialog({
    open,
    title,
    children,
    confirmLabel,
    danger = false,
    onConfirm,
    onClose,
}: ConfirmDialogProps) {
    const { t } = useTranslation();
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState<unknown>(null);
    const close = () => {
        setError(null);
        onClose();
    };
    const run = async () => {
        setBusy(true);
        setError(null);
        try {
            await onConfirm();
            close();
        } catch (e) {
            setError(e);
        } finally {
            setBusy(false);
        }
    };
    return (
        <Dialog
            open={open}
            title={title}
            onClose={close}
            footer={
                <>
                    <Button onClick={close}>{t('common.cancel')}</Button>
                    <Button variant={danger ? 'danger-solid' : 'primary'} busy={busy} onClick={() => void run()}>
                        {confirmLabel}
                    </Button>
                </>
            }
        >
            <div className='text-base'>{children}</div>
            {error !== null && (
                <InlineAlert tone='danger' live>
                    {errorMessage(t, error)}
                </InlineAlert>
            )}
        </Dialog>
    );
}
