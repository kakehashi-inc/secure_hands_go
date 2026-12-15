import languages from './languages.json';

/** Code of a language of the web interface, such as "ja" or "zh-Hant". */
export type Lang = string;

/**
 * How a language was translated: "reviewed" (ja and en) or "machine". The
 * value is fixed per language; a later review of a machine translation does
 * not change it.
 */
export type TranslationStatus = 'reviewed' | 'machine';

/** One language of the web interface. */
export interface Language {
    code: Lang;
    /** The name of the language in that language. */
    name: string;
    status: TranslationStatus;
}

/** The languages of the web interface, in the order of the language choices. */
export const LANGUAGES: readonly Language[] = languages as Language[];

/** The language used when nothing else selects one. */
export const DEFAULT_LANG: Lang = 'en';

/** Reports whether code is exactly the code of one of LANGUAGES. */
export function isLanguage(code: string): boolean {
    return LANGUAGES.some(l => l.code === code);
}

/** Reports whether the texts of lang are a machine translation. */
export function isMachineTranslated(lang: Lang): boolean {
    return LANGUAGES.find(l => l.code === lang)?.status === 'machine';
}
