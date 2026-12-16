import { useTranslation } from 'react-i18next';
import type { Language } from '../i18n/languages';

/**
 * The choice of a language in a language select: its name in that
 * language, marked as machine translated (in the language of the page)
 * when its status is machine.
 */
export function LanguageOption({ language }: { language: Language }) {
    const { t } = useTranslation();
    return (
        <option value={language.code} lang={language.code}>
            {language.status === 'machine' ? t('settings.languageMachine', { name: language.name }) : language.name}
        </option>
    );
}
