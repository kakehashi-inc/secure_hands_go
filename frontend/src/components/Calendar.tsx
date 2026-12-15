import { useEffect, useId, useRef, useState, type KeyboardEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { firstDayOfWeek, formatCalendarDate, formatMonthYear, weekdayNames } from '../i18n/format';
import {
    addDays,
    addMonths,
    compareDates,
    endOfWeek,
    formatIsoDate,
    monthGrid,
    startOfWeek,
    weekdayOrder,
    type CalendarDate,
} from '../lib/calendar';
import { Button } from './Button';
import { Dialog } from './Dialog';
import { Icon } from './Icon';
import { FOCUS_RING } from './styles';

export interface CalendarDialogProps {
    open: boolean;
    /** The chosen date, or null. */
    value: CalendarDate | null;
    /** The date shown when nothing is chosen. */
    today: CalendarDate;
    /** The earliest and latest dates that can be chosen. */
    min?: CalendarDate;
    max?: CalendarDate;
    onSelect: (d: CalendarDate) => void;
    onClose: () => void;
}

/**
 * A month calendar in a dialog for choosing a date (the date picker dialog
 * of WAI-ARIA): the arrow keys move by a day or a week, Page Up and Page
 * Down by a month (with Shift by a year), Home and End to the start and the
 * end of the week, Enter chooses and Escape closes. The weeks start on the
 * first day of the week of the page language.
 */
export function CalendarDialog({ open, value, today, min, max, onSelect, onClose }: CalendarDialogProps) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const firstDay = firstDayOfWeek(lang);
    const [focus, setFocus] = useState<CalendarDate>(value ?? today);
    const [shownFor, setShownFor] = useState<CalendarDate | null>(null);
    const labelId = useId();
    const grid = useRef<HTMLTableElement>(null);
    const moved = useRef(false);

    // Opening the dialog starts at the chosen date (or today).
    const start = value ?? today;
    if (open && shownFor === null) {
        setShownFor(start);
        setFocus(start);
    } else if (!open && shownFor !== null) {
        setShownFor(null);
    }

    // The chosen date gets the focus when the dialog opens and whenever the
    // keyboard moves it.
    const wasOpen = useRef(false);
    useEffect(() => {
        if (!open) {
            wasOpen.current = false;
            return;
        }
        if (!wasOpen.current || moved.current) {
            grid.current?.querySelector<HTMLButtonElement>(`button[data-date="${formatIsoDate(focus)}"]`)?.focus();
        }
        wasOpen.current = true;
        moved.current = false;
    }, [focus, open]);

    const allowed = (d: CalendarDate) =>
        (min === undefined || compareDates(d, min) >= 0) && (max === undefined || compareDates(d, max) <= 0);

    const move = (d: CalendarDate) => {
        moved.current = true;
        setFocus(d);
    };

    const onKey = (e: KeyboardEvent<HTMLTableElement>) => {
        let next: CalendarDate | null = null;
        switch (e.key) {
            case 'ArrowLeft':
                next = addDays(focus, -1);
                break;
            case 'ArrowRight':
                next = addDays(focus, 1);
                break;
            case 'ArrowUp':
                next = addDays(focus, -7);
                break;
            case 'ArrowDown':
                next = addDays(focus, 7);
                break;
            case 'PageUp':
                next = addMonths(focus, e.shiftKey ? -12 : -1);
                break;
            case 'PageDown':
                next = addMonths(focus, e.shiftKey ? 12 : 1);
                break;
            case 'Home':
                next = startOfWeek(focus, firstDay);
                break;
            case 'End':
                next = endOfWeek(focus, firstDay);
                break;
        }
        if (next !== null) {
            e.preventDefault();
            move(next);
        }
    };

    const weeks = monthGrid(focus.year, focus.month, firstDay);
    const names = weekdayNames(lang, 'short');
    const longNames = weekdayNames(lang, 'long');
    const order = weekdayOrder(firstDay);
    const todayIso = formatIsoDate(today);
    const valueIso = value === null ? '' : formatIsoDate(value);

    return (
        <Dialog
            open={open}
            title={t('dateInput.chooseDate')}
            onClose={onClose}
            footer={<Button onClick={onClose}>{t('common.cancel')}</Button>}
        >
            <div className='flex items-center justify-between gap-2'>
                <button
                    type='button'
                    onClick={() => setFocus(addMonths(focus, -1))}
                    aria-label={t('dateInput.previousMonth')}
                    className={`rounded p-1.5 text-ink hover:bg-subtle ${FOCUS_RING}`}
                >
                    <Icon name='chevron_left' className='text-xl' />
                </button>
                <p id={labelId} aria-live='polite' className='text-sm font-semibold'>
                    {formatMonthYear(focus.year, focus.month, lang)}
                </p>
                <button
                    type='button'
                    onClick={() => setFocus(addMonths(focus, 1))}
                    aria-label={t('dateInput.nextMonth')}
                    className={`rounded p-1.5 text-ink hover:bg-subtle ${FOCUS_RING}`}
                >
                    <Icon name='chevron_right' className='text-xl' />
                </button>
            </div>
            <table
                ref={grid}
                role='grid'
                aria-labelledby={labelId}
                className='w-full text-center text-sm'
                onKeyDown={onKey}
            >
                <thead>
                    <tr>
                        {order.map(w => (
                            <th key={w} scope='col' abbr={longNames[w]} className='py-1 text-xs font-medium text-muted'>
                                {names[w]}
                            </th>
                        ))}
                    </tr>
                </thead>
                <tbody>
                    {weeks.map(week => (
                        <tr key={formatIsoDate(week[0])}>
                            {week.map(d => {
                                const iso = formatIsoDate(d);
                                const inMonth = d.month === focus.month;
                                const selected = iso === valueIso;
                                const ok = allowed(d);
                                return (
                                    <td key={iso} aria-selected={selected} className='p-0.5'>
                                        <button
                                            type='button'
                                            data-date={iso}
                                            tabIndex={iso === formatIsoDate(focus) ? 0 : -1}
                                            aria-label={formatCalendarDate(d, lang)}
                                            aria-current={iso === todayIso ? 'date' : undefined}
                                            aria-disabled={!ok || undefined}
                                            onClick={() => {
                                                if (ok) {
                                                    onSelect(d);
                                                } else {
                                                    move(d);
                                                }
                                            }}
                                            className={
                                                `inline-flex size-9 items-center justify-center rounded-md ${FOCUS_RING} ` +
                                                (selected
                                                    ? 'bg-accent font-semibold text-accent-contrast'
                                                    : !ok
                                                      ? 'cursor-not-allowed text-muted line-through'
                                                      : inMonth
                                                        ? 'text-ink hover:bg-subtle'
                                                        : 'text-muted hover:bg-subtle') +
                                                (iso === todayIso && !selected ? ' ring-1 ring-line-strong' : '')
                                            }
                                        >
                                            {d.day}
                                        </button>
                                    </td>
                                );
                            })}
                        </tr>
                    ))}
                </tbody>
            </table>
            <p className='text-xs text-muted'>{t('dateInput.keyboardHelp')}</p>
        </Dialog>
    );
}
