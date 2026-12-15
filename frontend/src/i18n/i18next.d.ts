// Typed translation keys: t('page.login') is checked against locales/ja.json,
// so a typo or a missing key fails "yarn lint" instead of showing the key.
import 'i18next';
import type ja from './locales/ja.json';

declare module 'i18next' {
    interface CustomTypeOptions {
        defaultNS: 'translation';
        resources: {
            translation: typeof ja;
        };
        returnNull: false;
    }
}
