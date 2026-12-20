import { useId, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useNow } from '../hooks/useNow';
import { formatUtcOffset, utcToZonedTime } from '../i18n/format';
import { parseIsoDate, formatIsoDate, type CalendarDate } from '../lib/calendar';
import { padTimePart, parseTimeOfDay, type DateTimeValue, type MissingTime } from '../lib/dateTimeInput';
import { CalendarDialog } from './Calendar';
import { Icon } from './Icon';
import { ICON_BUTTON, INPUT_INLINE } from './styles';

export interface DateTimeFieldProps {
    legend: string;
    /** Keeps the legend for assistive technology only, where the screen already names the value. */
    hideLegend?: boolean;
    /** Keeps the time zone for assistive technology only, where the screen already shows it. */
    hideZone?: boolean;
    value: DateTimeValue;
    onChange: (value: DateTimeValue) => void;
    /** The IANA time zone that the value is read in. */
    timeZone: string;
    /** An error of the whole value (such as a time that is too late). */
    error?: string | null;
    /** The id of an error that the screen shows elsewhere. */
    describedBy?: string;
    /** The earliest and latest dates that the calendar offers. */
    min?: CalendarDate;
    max?: CalendarDate;
    /** What a date without a time means; the end of the day unless given. */
    missingTime?: MissingTime;
}

/**
 * The time zone that a date and time is read in and, for a value without a
 * time, what that means.
 */
export function DateTimeNote({
    timeZone,
    value,
    missingTime = 'end',
}: {
    timeZone: string;
    value?: DateTimeValue;
    missingTime?: MissingTime;
}) {
    const { t, i18n } = useTranslation();
    const offset = formatUtcOffset(timeZone, i18n.language, useNow());
    return (
        <>
            {offset === null
                ? t('dateInput.timeZone', { zone: timeZone })
                : t('dateInput.timeZoneOffset', { zone: timeZone, offset })}{' '}
            {value?.hour === '' &&
                value.minute === '' &&
                (missingTime === 'start' ? t('dateInput.startOfDay') : t('dateInput.endOfDay'))}
        </>
    );
}

const NUMERIC = { inputMode: 'numeric', autoComplete: 'off', spellCheck: false } as const;

/**
 * The date and time input of the screens: a "YYYY-MM-DD" field with a
 * calendar, and the hour and minute of the 24-hour clock in every language,
 * with the time zone that the value is read in. A missing time is the end
 * of the day, or its start with missingTime "start", as a note says while
 * the time is empty. The browser's own date and time inputs are not used,
 * so the input looks the same in every browser and language.
 */
export function DateTimeField({
    legend,
    hideLegend = false,
    hideZone = false,
    value,
    onChange,
    timeZone,
    error,
    describedBy,
    min,
    max,
    missingTime = 'end',
}: DateTimeFieldProps) {
    const { t } = useTranslation();
    const id = useId();
    const [calendar, setCalendar] = useState(false);
    const [dateError, setDateError] = useState(false);
    const [timeError, setTimeError] = useState(false);
    const wall = utcToZonedTime(useNow(), timeZone);
    const today = { year: wall.year, month: wall.month, day: wall.day };
    const errors = [
        dateError ? t('dateInput.dateInvalid') : null,
        timeError ? t('dateInput.timeInvalid') : null,
        error ?? null,
    ].filter((e): e is string => e !== null);
    const errorId = `${id}-err`;
    const zoneId = `${id}-zone`;
    const described = [zoneId, errors.length > 0 ? errorId : '', describedBy ?? ''].filter(Boolean).join(' ');

    const checkDate = (date: string) => setDateError(date.trim() !== '' && parseIsoDate(date.trim()) === null);
    const checkTime = (v: DateTimeValue) => setTimeError(parseTimeOfDay(v.hour, v.minute, missingTime) === null);

    return (
        <fieldset>
            <legend className={hideLegend ? 'sr-only' : 'mb-1 text-base font-medium text-ink'}>{legend}</legend>
            <div className='flex flex-wrap items-center gap-x-2 gap-y-1'>
                <div className='flex items-center'>
                    <input
                        {...NUMERIC}
                        className={`${INPUT_INLINE} w-40`}
                        placeholder='YYYY-MM-DD'
                        maxLength={10}
                        value={value.date}
                        aria-label={t('dateInput.date')}
                        aria-invalid={dateError || undefined}
                        aria-describedby={described}
                        onChange={e => onChange({ ...value, date: e.currentTarget.value })}
                        onBlur={e => checkDate(e.currentTarget.value)}
                    />
                    <button
                        type='button'
                        onClick={() => setCalendar(true)}
                        aria-label={t('dateInput.openCalendar')}
                        className={ICON_BUTTON}
                    >
                        <Icon name='calendar_month' className='text-xl' />
                    </button>
                </div>
                <div className='flex items-center gap-1'>
                    <input
                        {...NUMERIC}
                        className={`${INPUT_INLINE} w-15 text-center`}
                        placeholder='HH'
                        maxLength={2}
                        value={value.hour}
                        aria-label={t('dateInput.hour')}
                        aria-invalid={timeError || undefined}
                        aria-describedby={described}
                        onChange={e => onChange({ ...value, hour: e.currentTarget.value.replace(/\D/g, '') })}
                        onBlur={() => {
                            const next = { ...value, hour: padTimePart(value.hour) };
                            if (next.hour !== value.hour) {
                                onChange(next);
                            }
                            checkTime(next);
                        }}
                    />
                    <span aria-hidden='true'>:</span>
                    <input
                        {...NUMERIC}
                        className={`${INPUT_INLINE} w-15 text-center`}
                        placeholder='mm'
                        maxLength={2}
                        value={value.minute}
                        aria-label={t('dateInput.minute')}
                        aria-invalid={timeError || undefined}
                        aria-describedby={described}
                        onChange={e => onChange({ ...value, minute: e.currentTarget.value.replace(/\D/g, '') })}
                        onBlur={() => {
                            const next = { ...value, minute: padTimePart(value.minute) };
                            if (next.minute !== value.minute) {
                                onChange(next);
                            }
                            checkTime(next);
                        }}
                    />
                </div>
            </div>
            <p id={zoneId} className={hideZone ? 'sr-only' : 'mt-1 text-sm text-muted'}>
                <DateTimeNote timeZone={timeZone} value={value} missingTime={missingTime} />
            </p>
            {errors.length > 0 && (
                <p id={errorId} className='mt-1 text-sm font-medium text-danger'>
                    {errors.join(' ')}
                </p>
            )}
            <CalendarDialog
                open={calendar}
                value={parseIsoDate(value.date.trim())}
                today={today}
                min={min}
                max={max}
                onClose={() => setCalendar(false)}
                onSelect={d => {
                    setCalendar(false);
                    setDateError(false);
                    onChange({ ...value, date: formatIsoDate(d) });
                }}
            />
        </fieldset>
    );
}
