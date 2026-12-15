import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { api, apiFetch } from '../../api/client';
import { setQueryData } from '../../api/query';
import type { ChipId, ListPreferences, Me } from '../../api/types';
import { Checkbox } from '../../components/Field';
import { Section } from '../../components/PageHeader';
import { CHIP_IDS, chipsOf, MAX_CHIPS } from '../../lib/fileQuery';
import { useMe } from '../../session/session';

/**
 * The preferences of the file list: which chips of frequent conditions it
 * shows (at most six) and whether its keyboard shortcuts are on. A change
 * replaces the whole list preferences of the user at once.
 */
export function ListPreferencesSection({ onSaved, onError }: { onSaved: () => void; onError: (e: unknown) => void }) {
    const { t } = useTranslation();
    const me = useMe();
    const [pending, setPending] = useState<ListPreferences | null>(null);
    const prefs = pending ?? me.list_preferences;
    const chips = chipsOf(prefs.chips);
    const shortcuts = prefs.shortcuts_enabled !== false;

    const save = async (next: ListPreferences) => {
        setPending(next);
        try {
            const current = await apiFetch<Me>('/me');
            const merged: ListPreferences = { ...current.data.list_preferences, ...next };
            setQueryData(
                'me',
                await api<Me>('/me', { method: 'PATCH', body: { list_preferences: merged }, ifMatch: current.etag })
            );
            onSaved();
        } catch (e) {
            onError(e);
        } finally {
            setPending(null);
        }
    };

    const toggleChip = (id: ChipId, on: boolean) => {
        const list = on ? [...chips, id] : chips.filter(c => c !== id);
        void save({ ...prefs, chips: CHIP_IDS.filter(c => list.includes(c)) });
    };

    return (
        <Section title={t('preferences.list')} description={t('preferences.listDescription', { count: MAX_CHIPS })}>
            <fieldset>
                <legend className='mb-2 text-sm font-medium'>{t('preferences.chips')}</legend>
                <div className='grid gap-2 sm:grid-cols-2'>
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
                <p className='mt-2 text-xs text-muted'>
                    {t('preferences.chipsCount', { count: chips.length, max: MAX_CHIPS })}
                </p>
            </fieldset>
            <Checkbox
                label={t('preferences.shortcuts')}
                description={t('preferences.shortcutsDescription')}
                checked={shortcuts}
                disabled={pending !== null}
                onChange={e => void save({ ...prefs, shortcuts_enabled: e.currentTarget.checked })}
            />
        </Section>
    );
}
