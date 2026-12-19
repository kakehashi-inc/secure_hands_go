import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { api, apiFetch } from '../../api/client';
import type { ChipId, ListPreferences, Me } from '../../api/types';
import { Checkbox } from '../../components/Field';
import { Section } from '../../components/PageHeader';
import { CHIP_IDS, chipsOf, MAX_CHIPS } from '../../lib/fileQuery';
import { useMe } from '../../session/session';
import { SaveNote, type SavedRow, type SaveState } from './useMeSaver';

/**
 * The preferences of the file list: which chips of frequent conditions it
 * shows (at most six) and whether its keyboard shortcuts are on. A change
 * replaces the whole list preferences of the user at once.
 */
export function ListPreferencesSection({
    state,
    run,
}: {
    state: SaveState;
    run: (row: SavedRow, request: () => Promise<Me>) => Promise<boolean>;
}) {
    const { t } = useTranslation();
    const me = useMe();
    const [pending, setPending] = useState<ListPreferences | null>(null);
    const prefs = pending ?? me.list_preferences;
    const chips = chipsOf(prefs.chips);

    const save = async (row: SavedRow, next: ListPreferences) => {
        setPending(next);
        await run(row, async () => {
            const current = await apiFetch<Me>('/me');
            const merged: ListPreferences = { ...current.data.list_preferences, ...next };
            return api<Me>('/me', { method: 'PATCH', body: { list_preferences: merged }, ifMatch: current.etag });
        });
        setPending(null);
    };

    const toggleChip = (id: ChipId, on: boolean) => {
        const list = on ? [...chips, id] : chips.filter(c => c !== id);
        void save('chips', { ...prefs, chips: CHIP_IDS.filter(c => list.includes(c)) });
    };

    return (
        <Section title={t('preferences.list')}>
            <fieldset>
                <legend className='text-base font-medium'>{t('preferences.chips')}</legend>
                <p className='mb-2 flex flex-wrap gap-x-4 text-sm text-muted'>
                    {t('preferences.chipsCount', { count: chips.length, max: MAX_CHIPS })}
                    <SaveNote state={state} row='chips' />
                </p>
                <div className='grid gap-x-6 gap-y-2.5 sm:grid-cols-2 xl:grid-cols-3'>
                    {CHIP_IDS.map(id => {
                        const on = chips.includes(id);
                        return (
                            <Checkbox
                                key={id}
                                label={t(`chips.${id}`)}
                                checked={on}
                                disabled={pending !== null || (!on && chips.length >= MAX_CHIPS)}
                                onChange={e => toggleChip(id, e.currentTarget.checked)}
                            />
                        );
                    })}
                </div>
            </fieldset>
            <div className='flex flex-wrap items-center gap-x-4 gap-y-1 border-t border-line pt-4'>
                <Checkbox
                    label={t('preferences.shortcuts')}
                    description={t('preferences.shortcutsDescription')}
                    checked={prefs.shortcuts_enabled !== false}
                    disabled={pending !== null}
                    onChange={e => void save('shortcuts', { ...prefs, shortcuts_enabled: e.currentTarget.checked })}
                />
                <SaveNote state={state} row='shortcuts' />
            </div>
        </Section>
    );
}
