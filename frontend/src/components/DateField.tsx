import { useId, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useNow } from '../hooks/useNow';
import { utcToZonedTime } from '../i18n/format';
import { formatIsoDate, parseIsoDate } from '../lib/calendar';
import { CalendarDialog } from './Calendar';
import { Icon } from './Icon';
import { FOCUS_RING, INPUT } from './styles';

/**
 * A date without a time: a "YYYY-MM-DD" field with a calendar. The field
 * is checked when it loses the focus; today of the calendar is the date in
 * timeZone.
 */
export function DateField({
    label,
    value,
    onChange,
    timeZone,
}: {
    label: string;
    value: string;
    onChange: (value: string) => void;
    timeZone: string;
}) {
    const { t } = useTranslation();
    const id = useId();
    const [calendar, setCalendar] = useState(false);
    const [invalid, setInvalid] = useState(false);
    const wall = utcToZonedTime(useNow(), timeZone);
    return (
        <div>
            <label htmlFor={id} className='mb-1 block text-sm font-medium text-ink'>
                {label}
            </label>
            <div className='flex gap-1'>
                <input
                    id={id}
                    inputMode='numeric'
                    autoComplete='off'
                    spellCheck={false}
                    className={`${INPUT} w-36 font-mono`}
                    placeholder='YYYY-MM-DD'
                    maxLength={10}
                    value={value}
                    aria-invalid={invalid || undefined}
                    aria-describedby={invalid ? `${id}-err` : undefined}
                    onChange={e => onChange(e.currentTarget.value)}
                    onBlur={e =>
                        setInvalid(
                            e.currentTarget.value.trim() !== '' && parseIsoDate(e.currentTarget.value.trim()) === null
                        )
                    }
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
            {invalid && (
                <p id={`${id}-err`} className='mt-1 text-xs font-medium text-danger'>
                    {t('dateInput.dateInvalid')}
                </p>
            )}
            <CalendarDialog
                open={calendar}
                value={parseIsoDate(value.trim())}
                today={{ year: wall.year, month: wall.month, day: wall.day }}
                onClose={() => setCalendar(false)}
                onSelect={d => {
                    setCalendar(false);
                    setInvalid(false);
                    onChange(formatIsoDate(d));
                }}
            />
        </div>
    );
}
