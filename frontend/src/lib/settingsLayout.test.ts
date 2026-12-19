import { describe, expect, it } from 'vitest';
import type { SettingDefinition } from '../api/types';
import ja from '../i18n/locales/ja.json';
import { layoutSection } from './settingsLayout';
import { SETTING_SECTIONS } from './settingsForm';

function def(key: string): SettingDefinition {
    return { key } as SettingDefinition;
}

/** The keys of the settings that the texts name, as "category.name". */
const NAMED = Object.entries(ja.settingKeys).flatMap(([prefix, names]) =>
    Object.keys(names).map(name => `${prefix}.${name}`)
);

describe('layoutSection', () => {
    it('groups the settings and folds the rarely changed ones', () => {
        const { groups, advanced } = layoutSection('encryption', [
            def('e2e.blob_fallback_max_bytes'),
            def('encryption.e2e_policy'),
            def('encryption.server_policy'),
        ]);
        expect(groups.map(g => g.map(d => d.key))).toEqual([['encryption.server_policy', 'encryption.e2e_policy']]);
        expect(advanced.map(d => d.key)).toEqual(['e2e.blob_fallback_max_bytes']);
    });

    it('keeps a setting that the layout does not name in a last group', () => {
        const { groups } = layoutSection('hotlink', [def('hotlink.new'), def('hotlink.enabled')]);
        expect(groups.map(g => g.map(d => d.key))).toEqual([['hotlink.enabled'], ['hotlink.new']]);
    });

    it('places every setting exactly once', () => {
        const placed = SETTING_SECTIONS.flatMap(section => {
            const named = NAMED.map(def);
            const { groups, advanced } = layoutSection(section, named);
            const last = groups.at(-1) ?? [];
            // The last group holds the settings of the other sections.
            return [...groups.filter(g => g !== last).flat(), ...advanced].map(d => d.key);
        });
        expect([...placed].sort()).toEqual([...NAMED].sort());
    });
});
