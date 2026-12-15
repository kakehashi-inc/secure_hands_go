import { useId, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { api } from '../api/client';
import { useQuery } from '../api/query';
import type { Timezones } from '../api/types';
import { formatTimeOfDay, formatUtcOffset } from '../i18n/format';
import { INPUT } from './styles';

/** Reads the time zones that the server accepts. */
export function useTimezones(): string[] | undefined {
    return useQuery<Timezones>('system/timezones', () => api<Timezones>('/system/timezones')).data?.items;
}

export interface TimezonePickerProps {
    label: string;
    value: string;
    onChange: (zone: string) => void;
    /** An option with the value "" before the zones, such as the site default. */
    emptyOption?: string;
    disabled?: boolean;
}

/**
 * Chooses a time zone of the server's list: a search field that narrows a
 * list of eight rows, each with its UTC offset and current time.
 */
export function TimezonePicker({ label, value, onChange, emptyOption, disabled }: TimezonePickerProps) {
    const { t, i18n } = useTranslation();
    const id = useId();
    const zones = useTimezones();
    const [search, setSearch] = useState('');
    const [now] = useState(() => Date.now());
    const lang = i18n.language;
    const options = useMemo(() => {
        const words = search.trim().toLowerCase().split(/\s+/).filter(Boolean);
        const shown = (zones ?? []).filter(z => {
            const name = z.toLowerCase();
            return z === value || words.every(w => name.includes(w));
        });
        return shown.map(zone => {
            const offset = formatUtcOffset(zone, lang, now);
            const time = formatTimeOfDay(now, zone);
            return { zone, text: offset === null ? `${zone} (${time})` : `${zone} (${offset}, ${time})` };
        });
    }, [zones, search, value, lang, now]);
    return (
        <fieldset disabled={disabled} className='min-w-0'>
            <legend className='mb-1 text-sm font-medium text-ink'>{label}</legend>
            <label htmlFor={`${id}-search`} className='sr-only'>
                {t('timezone.search')}
            </label>
            <input
                id={`${id}-search`}
                type='search'
                className={INPUT}
                value={search}
                onChange={e => setSearch(e.currentTarget.value)}
                spellCheck={false}
                autoCapitalize='none'
                placeholder={t('timezone.search')}
            />
            <label htmlFor={`${id}-list`} className='sr-only'>
                {label}
            </label>
            <select
                id={`${id}-list`}
                size={8}
                className={`${INPUT} mt-2`}
                value={value}
                onChange={e => onChange(e.currentTarget.value)}
            >
                {emptyOption !== undefined && <option value=''>{emptyOption}</option>}
                {options.map(o => (
                    <option key={o.zone} value={o.zone}>
                        {o.text}
                    </option>
                ))}
            </select>
        </fieldset>
    );
}
