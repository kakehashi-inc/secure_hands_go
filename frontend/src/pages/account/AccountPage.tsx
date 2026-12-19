import { useId, useState } from 'react';
import { useTranslation } from 'react-i18next';
import type { Me, Theme } from '../../api/types';
import { FieldRow } from '../../components/FieldRow';
import { LanguageOption } from '../../components/LanguageOption';
import { Section } from '../../components/PageHeader';
import { Segmented } from '../../components/Segmented';
import { INPUT } from '../../components/styles';
import { TimezoneSelect } from '../../components/TimezonePicker';
import { useDebouncedSave } from '../../hooks/useDebouncedSave';
import { useDocumentTitle } from '../../hooks/useDocumentTitle';
import { LANGUAGES } from '../../i18n/languages';
import { MAX_DISPLAY_NAME, validDisplayName } from '../../lib/names';
import { applyTheme, useMe } from '../../session/session';
import { EmailRow } from './EmailRow';
import { ListPreferencesSection } from './ListPreferencesSection';
import { PasswordRow } from './PasswordRow';
import { TwoFactorRow } from './TwoFactorRow';
import { SaveNote, useMeSaver } from './useMeSaver';

/** The rows of a section, with a rule between them. */
const ROWS = 'divide-y divide-line *:py-3 *:first:pt-0 *:last:pb-0';
/** A control of a row and the note to its right. */
const CONTROL = 'flex flex-wrap items-center gap-x-4 gap-y-1';

const THEMES: readonly Theme[] = ['auto', 'light', 'dark'];

/**
 * /account: the settings of the signed-in user in one page: the name, the
 * email address, the password and two-factor authentication, the theme, the
 * language and the time zone, and the file list. A changed value of the
 * page is saved at once; the address, the password and two-factor
 * authentication change in dialogs.
 */
export function AccountPage() {
    const { t } = useTranslation();
    useDocumentTitle(t('page.account'));
    const me = useMe();
    const id = useId();
    const { state, run, save } = useMeSaver();
    const [name, setName] = useDebouncedSave(me.display_name, v => save('name', { display_name: v }), validDisplayName);
    const [zone, setZone] = useDebouncedSave(me.timezone, v => save('timezone', { timezone: v }));
    const nameError = validDisplayName(name) ? null : t('validation.displayName', { limit: MAX_DISPLAY_NAME });

    // The language and the theme being saved, shown as chosen until the
    // saved user replaces them.
    const [pendingLanguage, setPendingLanguage] = useState<Me['language'] | null>(null);
    const [pendingTheme, setPendingTheme] = useState<Theme | null>(null);

    const chooseLanguage = async (language: Me['language']) => {
        setPendingLanguage(language);
        await save('language', { language });
        setPendingLanguage(null);
    };

    const chooseTheme = async (theme: Theme) => {
        setPendingTheme(theme);
        applyTheme(theme);
        if (!(await save('theme', { theme }))) {
            applyTheme(me.theme);
        }
        setPendingTheme(null);
    };

    return (
        <div className='space-y-6'>
            <Section title={t('preferences.profile')}>
                <div className={ROWS}>
                    <FieldRow label={t('settings.displayName')} htmlFor={`${id}-name`}>
                        <div className={CONTROL}>
                            <div className='w-full max-w-sm'>
                                <input
                                    id={`${id}-name`}
                                    className={INPUT}
                                    value={name}
                                    maxLength={MAX_DISPLAY_NAME * 2}
                                    autoComplete='name'
                                    aria-invalid={nameError !== null || undefined}
                                    aria-describedby={nameError !== null ? `${id}-name-err` : undefined}
                                    onChange={e => setName(e.currentTarget.value)}
                                />
                            </div>
                            <SaveNote state={state} row='name' />
                        </div>
                        {nameError !== null && (
                            <p id={`${id}-name-err`} className='mt-1 text-sm font-medium text-danger'>
                                {nameError}
                            </p>
                        )}
                    </FieldRow>
                    <EmailRow />
                    <PasswordRow />
                    <TwoFactorRow />
                </div>
            </Section>
            <Section title={t('preferences.display')}>
                <div className={ROWS}>
                    <FieldRow role='radiogroup' label={t('settings.theme')}>
                        <div className={CONTROL}>
                            <Segmented
                                value={pendingTheme ?? me.theme}
                                onChange={v => void chooseTheme(v)}
                                options={THEMES.map(v => ({ value: v, label: t(`settings.themes.${v}`) }))}
                            />
                            <SaveNote state={state} row='theme' />
                        </div>
                    </FieldRow>
                    <FieldRow label={t('settings.language')} htmlFor={`${id}-language`}>
                        <div className={CONTROL}>
                            <div className='w-full max-w-sm'>
                                <select
                                    id={`${id}-language`}
                                    className={INPUT}
                                    value={pendingLanguage ?? me.language}
                                    onChange={e => void chooseLanguage(e.currentTarget.value as Me['language'])}
                                >
                                    {LANGUAGES.map(l => (
                                        <LanguageOption key={l.code} language={l} />
                                    ))}
                                </select>
                            </div>
                            <SaveNote state={state} row='language' />
                        </div>
                    </FieldRow>
                    <FieldRow label={t('settings.timezone')} htmlFor={`${id}-timezone`}>
                        <div className={CONTROL}>
                            <div className='w-full max-w-sm'>
                                <TimezoneSelect id={`${id}-timezone`} value={zone} onChange={setZone} />
                            </div>
                            <SaveNote state={state} row='timezone' />
                        </div>
                    </FieldRow>
                </div>
            </Section>
            <ListPreferencesSection state={state} run={run} />
        </div>
    );
}
