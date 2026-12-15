import i18n, { type Resource, type ResourceKey } from 'i18next';
import { initReactI18next } from 'react-i18next';
import { DEFAULT_LANG, LANGUAGES, isLanguage, type Lang } from './languages';
import en from './locales/en.json';
import ja from './locales/ja.json';
import { matchLanguage } from './match';

// en and ja are in the bundle because every language falls back to them; the
// other languages are separate files loaded when used.
const bundled: Resource = { en: { translation: en }, ja: { translation: ja } };
const lazy = import.meta.glob<{ default: ResourceKey }>([
    './locales/*.json',
    '!./locales/en.json',
    '!./locales/ja.json',
]);

/**
 * Returns the language of the page: the lang of <html> that the server chose,
 * or, when it is not a language of the web interface (the development server),
 * the first match of the browser's languages, or en.
 */
export function pageLanguage(): Lang {
    const lang = document.documentElement.lang;
    if (isLanguage(lang)) {
        return lang;
    }
    return matchLanguage(navigator.languages) ?? DEFAULT_LANG;
}

/** Loads the texts of lang unless they are already loaded. */
async function loadLanguage(lang: Lang): Promise<void> {
    if (i18n.hasResourceBundle(lang, 'translation')) {
        return;
    }
    const load = lazy[`./locales/${lang}.json`];
    if (load === undefined) {
        throw new Error(`no texts for the language ${lang}`);
    }
    const texts = await load();
    i18n.addResourceBundle(lang, 'translation', texts.default);
}

/**
 * Starts i18next in the language of the page after its texts are loaded, and
 * returns the language. When the texts cannot be loaded, the page is shown in
 * en. <html lang> is set to the language used.
 */
export async function startI18n(): Promise<Lang> {
    await i18n.use(initReactI18next).init({
        resources: bundled,
        lng: DEFAULT_LANG,
        supportedLngs: LANGUAGES.map(l => l.code),
        // Missing texts come from en and then ja; zh-Hans and zh-Hant do not
        // fill in for each other.
        fallbackLng: ['en', 'ja'],
        load: 'currentOnly',
        nonExplicitSupportedLngs: false,
        returnNull: false,
        returnEmptyString: false,
        // React escapes the values it renders.
        interpolation: { escapeValue: false },
    });
    let lang = pageLanguage();
    try {
        await loadLanguage(lang);
    } catch (e) {
        console.error('failed to load the texts of the page language; showing English', e);
        lang = DEFAULT_LANG;
    }
    await changeLanguage(lang);
    return lang;
}

/**
 * Switches the texts to lang after they are loaded, and sets <html lang> to
 * lang.
 */
export async function changeLanguage(lang: Lang): Promise<void> {
    await loadLanguage(lang);
    await i18n.changeLanguage(lang);
    document.documentElement.lang = lang;
}

export default i18n;
