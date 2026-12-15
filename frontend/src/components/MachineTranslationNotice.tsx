import { useTranslation } from 'react-i18next';
import { isMachineTranslated } from '../i18n/languages';

/** The note at the bottom of every page shown in a machine-translated language. */
export function MachineTranslationNotice() {
    const { t, i18n } = useTranslation();
    if (!isMachineTranslated(i18n.language)) {
        return null;
    }
    return <p className='px-4 py-6 text-center text-xs text-muted'>{t('machineTranslation.notice')}</p>;
}
