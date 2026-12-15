import type { Lang } from './languages';

/** The longest language tag (in UTF-8 bytes) that is matched. */
const MAX_TAG_BYTES = 64;

/**
 * The primary language subtags that need no script or region, with their
 * language. zh and yue are matched separately.
 */
const PRIMARY_LANGUAGES: Readonly<Record<string, Lang>> = {
    ja: 'ja',
    en: 'en',
    ko: 'ko',
    vi: 'vi',
    ne: 'ne',
    my: 'my',
    th: 'th',
    de: 'de',
    fr: 'fr',
    fil: 'fil',
    tl: 'fil',
    id: 'id',
    in: 'id',
    pt: 'pt-BR',
    es: 'es',
};

const ALPHA = /^[a-z]+$/;
const DIGITS = /^[0-9]+$/;

/**
 * Returns the language that the language tag selects, or null.
 *
 * A tag longer than 64 bytes selects none. "_" counts as "-" and case is
 * ignored. A one-character subtag and everything after it are not read, so a
 * tag starting with "x" or "i" selects none. Up to three three-letter subtags
 * right after the primary language are extended languages and are skipped;
 * after them, a four-letter subtag is the script and then a two-letter or
 * three-digit subtag is the region. zh and yue select zh-Hans for the script
 * Hans and zh-Hant for Hant; without a script, zh-Hant for the regions TW, HK
 * and MO and zh-Hans for any other region; without either, zh-Hant when the
 * primary or an extended language is yue and zh-Hans otherwise.
 */
export function matchTag(tag: string): Lang | null {
    if (new TextEncoder().encode(tag).length > MAX_TAG_BYTES) {
        return null;
    }
    // U+0130 lowers to "i" here as in Go's simple case mapping, not to the
    // two characters of the full mapping.
    let subtags = tag.replaceAll('_', '-').replaceAll('\u0130', 'i').toLowerCase().split('-');
    const single = subtags.findIndex(s => s.length === 1);
    if (single >= 0) {
        subtags = subtags.slice(0, single);
    }
    if (subtags.length === 0) {
        return null;
    }
    const [primary, ...rest] = subtags;
    const lang = Object.hasOwn(PRIMARY_LANGUAGES, primary) ? PRIMARY_LANGUAGES[primary] : undefined;
    if (lang !== undefined) {
        return lang;
    }
    if (primary !== 'zh' && primary !== 'yue') {
        return null;
    }
    let yue = primary === 'yue';
    for (let n = 0; n < 3 && rest.length > 0 && rest[0].length === 3 && ALPHA.test(rest[0]); n++) {
        yue ||= rest[0] === 'yue';
        rest.shift();
    }
    let script = '';
    let region = '';
    if (rest.length > 0 && rest[0].length === 4 && ALPHA.test(rest[0])) {
        script = rest.shift() ?? '';
    }
    if (
        rest.length > 0 &&
        ((rest[0].length === 2 && ALPHA.test(rest[0])) || (rest[0].length === 3 && DIGITS.test(rest[0])))
    ) {
        region = rest[0];
    }
    if (script === 'hans') {
        return 'zh-Hans';
    }
    if (script === 'hant') {
        return 'zh-Hant';
    }
    if (region === 'tw' || region === 'hk' || region === 'mo') {
        return 'zh-Hant';
    }
    if (region !== '') {
        return 'zh-Hans';
    }
    return yue ? 'zh-Hant' : 'zh-Hans';
}

/** Returns the language that the first matching tag of tags selects, or null. */
export function matchLanguage(tags: readonly string[]): Lang | null {
    for (const tag of tags) {
        const lang = matchTag(tag);
        if (lang !== null) {
            return lang;
        }
    }
    return null;
}
