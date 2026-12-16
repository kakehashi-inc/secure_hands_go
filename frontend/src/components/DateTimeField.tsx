import { useId, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useNow } from '../hooks/useNow';
import { formatUtcOffset, utcToZonedTime } from '../i18n/format';
import { parseIsoDate, formatIsoDate, type CalendarDate } from '../lib/calendar';
import { padTimePart, parseTimeOfDay, type DateTimeValue, type MissingTime } from '../lib/dateTimeInput';
import { CalendarDialog } from './Calendar';
import { Icon } from './Icon';
import { FOCUS_RING, INPUT } from './styles';

export interface DateTimeFieldProps {
    legend: string;
    value: DateTimeValue;
    onChange: (value: DateTimeValue) => void;
    /** The IANA time zone that the value is read in. */
    timeZone: string;
    /** An error of the whole value (such as a time that is too late). */
    error?: string | null;
    /** The earliest and latest dates that the calendar offers. */
    min?: CalendarDate;
    max?: CalendarDate;
    /** What a date without a time means; the end of the day unless given. */
    missingTime?: MissingTime;
}

const NUMERIC = { inputMode: 'numeric', autoComplete: 'off', spellCheck: false } as const;

/**
 * The date and time input of the screens: a "YYYY-MM-DD" field with a
 * calendar, and the hour and minute of the 24-hour clock in every language,
 * with the time zone that the value is read in. A missing time is the end
 * of the day, or its start with missingTime "start". The browser's own date
 * and time inputs are not used, so the input looks the same in every
 * browser and language.
 */
export function DateTimeField({
    legend,
    value,
    onChange,
    timeZone,
    error,
    min,
    max,
    missingTime = 'end',
}: DateTimeFieldProps) {
    const { t, i18n } = useTranslation();
    const id = useId();
    const [calendar, setCalendar] = useState(false);
    const [dateError, setDateError] = useState(false);
    const [timeError, setTimeError] = useState(false);
    const now = useNow();
    const wall = utcToZonedTime(now, timeZone);
    const today = { year: wall.year, month: wall.month, day: wall.day };
    const offset = formatUtcOffset(timeZone, i18n.language, now);
    const errors = [
        dateError ? t('dateInput.dateInvalid') : null,
        timeError ? t('dateInput.timeInvalid') : null,
        error ?? null,
    ].filter((e): e is string => e !== null);
    const errorId = `${id}-err`;
    const zoneId = `${id}-zone`;
    const described = [zoneId, errors.length > 0 ? errorId : ''].filter(Boolean).join(' ');

    const checkDate = (date: string) => setDateError(date.trim() !== '' && parseIsoDate(date.trim()) === null);
    const checkTime = (v: DateTimeValue) => setTimeError(parseTimeOfDay(v.hour, v.minute, missingTime) === null);

    return (
        <fieldset>
            <legend className='mb-1 text-sm font-medium text-ink'>{legend}</legend>
            <div className='flex flex-wrap items-end gap-3'>
                <div>
                    <label htmlFor={`${id}-date`} className='mb-1 block text-xs text-muted'>
                        {t('dateInput.date')}
                    </label>
                    <div className='flex gap-1'>
                        <input
                            id={`${id}-date`}
                            {...NUMERIC}
                            className={`${INPUT} w-36 font-mono`}
                            placeholder='YYYY-MM-DD'
                            maxLength={10}
                            value={value.date}
                            aria-invalid={dateError || undefined}
                            aria-describedby={described}
                            onChange={e => onChange({ ...value, date: e.currentTarget.value })}
                            onBlur={e => checkDate(e.currentTarget.value)}
                        />
                        <button
                            type='button'
                            onClick={() => setCalendar(true)}
                            aria-label={t('dateInput.openCalendar')}
                            className={`rounded-md border border-line-strong px-2 text-ink hover:bg-subtle ${FOCUS_RING}`}
                        >
                            <Icon name='calendar_month' className='text-xl' />
                        </button>
                    </div>
                </div>
                <div className='flex items-end gap-1'>
                    <div>
                        <label htmlFor={`${id}-hour`} className='mb-1 block text-xs text-muted'>
                            {t('dateInput.hour')}
                        </label>
                        <input
                            id={`${id}-hour`}
                            {...NUMERIC}
                            className={`${INPUT} w-14 text-center font-mono`}
                            placeholder='HH'
                            maxLength={2}
                            value={value.hour}
                            aria-invalid={timeError || undefined}
                            aria-describedby={described}
                            onChange={e => onChange({ ...value, hour: e.currentTarget.value.replace(/\D/g, '') })}
                            onBlur={() => {
                                const next = { ...value, hour: padTimePart(value.hour) };
                                onChange(next);
                                checkTime(next);
                            }}
                        />
                    </div>
                    <span aria-hidden='true' className='pb-2 font-mono'>
                        :
                    </span>
                    <div>
                        <label htmlFor={`${id}-minute`} className='mb-1 block text-xs text-muted'>
                            {t('dateInput.minute')}
                        </label>
                        <input
                            id={`${id}-minute`}
                            {...NUMERIC}
                            className={`${INPUT} w-14 text-center font-mono`}
                            placeholder='mm'
                            maxLength={2}
                            value={value.minute}
                            aria-invalid={timeError || undefined}
                            aria-describedby={described}
                            onChange={e => onChange({ ...value, minute: e.currentTarget.value.replace(/\D/g, '') })}
                            onBlur={() => {
                                const next = { ...value, minute: padTimePart(value.minute) };
                                onChange(next);
                                checkTime(next);
                            }}
                        />
                    </div>
                </div>
            </div>
            <p id={zoneId} className='mt-1 text-xs text-muted'>
                {offset === null
                    ? t('dateInput.timeZone', { zone: timeZone })
                    : t('dateInput.timeZoneOffset', { zone: timeZone, offset })}{' '}
                {missingTime === 'start' ? t('dateInput.startOfDay') : t('dateInput.endOfDay')}
            </p>
            {errors.length > 0 && (
                <p id={errorId} className='mt-1 text-xs font-medium text-danger'>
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
