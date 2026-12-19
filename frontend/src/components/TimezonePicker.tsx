import { useId, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { api } from '../api/client';
import { useQuery } from '../api/query';
import type { Timezones } from '../api/types';
import { formatTimeOfDay, formatUtcOffset } from '../i18n/format';
import { groupTimezones } from '../lib/timezones';
import { INPUT } from './styles';

/** Reads the time zones that the server accepts. */
export function useTimezones(): string[] | undefined {
    return useQuery<Timezones>('system/timezones', () => api<Timezones>('/system/timezones')).data?.items;
}

export interface TimezoneSelectProps {
    id: string;
    value: string;
    onChange: (zone: string) => void;
    /** An option with the value "" before the zones, such as the site default. */
    emptyOption?: string;
    disabled?: boolean;
}

/**
 * The select of a time zone of the server's list, by region; each city
 * shows its UTC offset and the time there.
 */
export function TimezoneSelect({ id, value, onChange, emptyOption, disabled }: TimezoneSelectProps) {
    const { i18n } = useTranslation();
    const zones = useTimezones();
    const [now] = useState(() => Date.now());
    const lang = i18n.language;
    const groups = useMemo(() => {
        const known = zones ?? [];
        return groupTimezones(value === '' || known.includes(value) ? known : [value, ...known]).map(g => ({
            region: g.region,
            options: g.zones.map(({ zone, city }) => {
                const offset = formatUtcOffset(zone, lang, now);
                const time = formatTimeOfDay(now, zone);
                return { zone, text: offset === null ? `${city} (${time})` : `${city} (${offset}, ${time})` };
            }),
        }));
    }, [zones, value, lang, now]);
    const option = (o: { zone: string; text: string }) => (
        <option key={o.zone} value={o.zone}>
            {o.text}
        </option>
    );
    return (
        <select
            id={id}
            className={INPUT}
            value={value}
            disabled={disabled}
            onChange={e => onChange(e.currentTarget.value)}
        >
            {emptyOption !== undefined && <option value=''>{emptyOption}</option>}
            {groups.map(g =>
                g.region === null ? (
                    g.options.map(option)
                ) : (
                    <optgroup key={g.region} label={g.region}>
                        {g.options.map(option)}
                    </optgroup>
                )
            )}
        </select>
    );
}

/** A labelled TimezoneSelect. */
export function TimezonePicker({ label, ...rest }: { label: string } & Omit<TimezoneSelectProps, 'id'>) {
    const id = useId();
    return (
        <div>
            <label htmlFor={id} className='mb-1 block text-base font-medium text-ink'>
                {label}
            </label>
            <TimezoneSelect id={id} {...rest} />
        </div>
    );
}
