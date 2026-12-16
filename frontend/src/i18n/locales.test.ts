// Checks of the translation files of the web interface against ja.json, the
// list of languages and the texts of the server.
import { describe, expect, it } from 'vitest';
import { LANGUAGES } from './languages';

type Tree = { [key: string]: string | Tree };

const files = import.meta.glob<Tree>('./locales/*.json', { eager: true, import: 'default' });
const serverFiles = import.meta.glob('../../../app/modules/i18n/locales/*.json');

const PLURAL_SUFFIX = /_(zero|one|two|few|many|other)$/;

/** The texts of every language, by dotted key. */
const texts: Record<string, Record<string, string>> = {};
for (const [path, tree] of Object.entries(files)) {
    texts[codeOf(path)] = flatten(tree);
}

function codeOf(path: string): string {
    return path.replace(/^.*\//, '').replace(/\.json$/, '');
}

function flatten(tree: Tree, prefix = '', out: Record<string, string> = {}): Record<string, string> {
    for (const [k, v] of Object.entries(tree)) {
        if (typeof v === 'string') {
            out[prefix + k] = v;
        } else {
            flatten(v, `${prefix}${k}.`, out);
        }
    }
    return out;
}

/** The key without its plural suffix. */
function baseKey(key: string): string {
    return key.replace(PLURAL_SUFFIX, '');
}

/** The keys of a language grouped by base key, with the plural suffixes of each. */
function byBase(t: Record<string, string>): Map<string, Set<string>> {
    const out = new Map<string, Set<string>>();
    for (const key of Object.keys(t)) {
        const base = baseKey(key);
        const suffixes = out.get(base) ?? new Set<string>();
        const m = PLURAL_SUFFIX.exec(key);
        suffixes.add(m ? m[1] : '');
        out.set(base, suffixes);
    }
    return out;
}

/** The plural categories of a language. */
function pluralCategories(lang: string): Set<string> {
    return new Set(new Intl.PluralRules(lang).resolvedOptions().pluralCategories);
}

/** The placeholder names and the <Trans> tag names of a text. */
function markers(text: string): string {
    const placeholders = [...text.matchAll(/\{\{\s*([^}\s,]+)[^}]*\}\}/g)].map(m => `{{${m[1]}}}`);
    const tags = [...text.matchAll(/<\/?([A-Za-z0-9]+)\s*\/?>/g)].map(m => `<${m[1]}>`);
    return [...new Set([...placeholders, ...tags])].sort().join(' ');
}

/** Reports whether the base key is complete in the language: every variant it needs. */
function complete(lang: string, base: string, jaSuffixes: Set<string>, langKeys: Map<string, Set<string>>): boolean {
    const have = langKeys.get(base);
    if (have === undefined) {
        return false;
    }
    if (jaSuffixes.has('')) {
        return have.has('');
    }
    const want = pluralCategories(lang);
    return have.size === want.size && [...want].every(c => have.has(c));
}

const ja = texts.ja;
const jaBase = byBase(ja);

describe('translation files', () => {
    it('cover exactly the languages of languages.json and of the server texts', () => {
        const codes = LANGUAGES.map(l => l.code).sort();
        expect(Object.keys(texts).sort()).toEqual(codes);
        expect(Object.keys(serverFiles).map(codeOf).sort()).toEqual(codes);
        expect(LANGUAGES.filter(l => l.status === 'reviewed').map(l => l.code)).toEqual(['ja', 'en']);
    });

    it('give ja and en the same base keys', () => {
        expect([...byBase(texts.en).keys()].sort()).toEqual([...jaBase.keys()].sort());
    });

    it('name Shared in en wherever ja names 共用', () => {
        let checked = 0;
        for (const [key, value] of Object.entries(texts.en)) {
            const base = baseKey(key);
            const jaText = ja[jaBase.get(base)?.has('') ? base : `${base}_other`] ?? '';
            if (jaText.includes('共用')) {
                checked++;
                expect(value, `en: ${key}`).toMatch(/\bShared\b/);
            }
        }
        expect(checked).toBeGreaterThan(0);
    });

    it.each(LANGUAGES.map(l => l.code))('%s has no key that ja lacks and no empty text', lang => {
        const t = texts[lang];
        for (const [key, value] of Object.entries(t)) {
            expect(jaBase.has(baseKey(key)), `${lang}: ${key} is not in ja`).toBe(true);
            expect(value, `${lang}: ${key} is empty`).not.toBe('');
        }
    });

    it.each(LANGUAGES.map(l => l.code))('%s keeps the placeholders and tags of ja', lang => {
        for (const [key, value] of Object.entries(texts[lang])) {
            const base = baseKey(key);
            const jaKey = jaBase.get(base)?.has('') ? base : `${base}_other`;
            expect(markers(value), `${lang}: ${key}`).toBe(markers(ja[jaKey] ?? ''));
        }
    });

    it.each(LANGUAGES.map(l => l.code))('%s uses exactly its plural categories', lang => {
        const want = pluralCategories(lang);
        for (const [base, suffixes] of byBase(texts[lang])) {
            if (suffixes.has('')) {
                expect(suffixes.size, `${lang}: ${base} is both plural and not`).toBe(1);
                continue;
            }
            expect(suffixes.has('zero'), `${lang}: ${base}_zero`).toBe(false);
            expect([...suffixes].sort(), `${lang}: ${base}`).toEqual([...want].sort());
        }
    });

    it('cover every key in the reviewed languages', () => {
        const report: string[] = [];
        for (const { code, status } of LANGUAGES) {
            const langKeys = byBase(texts[code]);
            let done = 0;
            for (const [base, suffixes] of jaBase) {
                if (complete(code, base, suffixes, langKeys)) {
                    done++;
                }
            }
            const rate = (100 * done) / jaBase.size;
            report.push(`${code} ${rate.toFixed(1)}% (${done}/${jaBase.size})`);
            if (status === 'reviewed') {
                expect(done, `${code} coverage`).toBe(jaBase.size);
            }
        }
        console.log(`translation coverage:\n  ${report.join('\n  ')}`);
    });
});
