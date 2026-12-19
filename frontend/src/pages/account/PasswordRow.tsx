import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Button } from '../../components/Button';
import { Dialog } from '../../components/Dialog';
import { FieldRow } from '../../components/FieldRow';
import { PasswordChangeForm } from '../../components/PasswordChangeForm';
import { CONTROL_HEIGHT } from '../../components/styles';

/** The password of the signed-in user: never shown, with its change in a dialog. */
export function PasswordRow() {
    const { t } = useTranslation();
    const [open, setOpen] = useState(false);
    return (
        <FieldRow label={t('security.password')}>
            <div className={`flex ${CONTROL_HEIGHT} flex-wrap items-center justify-between gap-x-4 gap-y-1`}>
                <span aria-hidden='true'>********</span>
                <Button size='sm' onClick={() => setOpen(true)}>
                    {t('security.change')}
                </Button>
            </div>
            <Dialog open={open} title={t('page.passwordChange')} onClose={() => setOpen(false)}>
                <PasswordChangeForm />
            </Dialog>
        </FieldRow>
    );
}
