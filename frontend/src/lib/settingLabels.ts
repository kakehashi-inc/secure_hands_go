// The texts of the settings of the definition, whose keys come from the
// server: a setting that the texts do not name shows its key.
import i18next, { type TFunction } from 'i18next';

/** Returns the text of path, a key built at run time, or undefined when no language has it. */
function lookup(t: TFunction, path: string): string | undefined {
    return i18next.exists(path) ? (t as unknown as (key: string) => string)(path) : undefined;
}

/** Returns the name of the setting key. */
export function settingLabel(t: TFunction, key: string): string {
    return lookup(t, `settingKeys.${key}`) ?? key;
}

/** Returns the explanation of the setting key, or undefined when it has none. */
export function settingHelp(t: TFunction, key: string): string | undefined {
    return lookup(t, `settingHelp.${key}`);
}

/** Returns the name of the choice value of the setting key. */
export function choiceLabel(t: TFunction, key: string, value: string): string {
    return lookup(t, `settingChoices.${key}.${value}`) ?? value;
}
