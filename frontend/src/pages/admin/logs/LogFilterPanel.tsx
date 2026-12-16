import { useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { Button } from '../../../components/Button';
import { DateTimeField } from '../../../components/DateTimeField';
import { Checkbox, SelectField, TextField } from '../../../components/Field';
import { CARD } from '../../../components/styles';
import {
    EMPTY_DATE_TIME,
    dateTimeValueOf,
    readDateTime,
    type DateTimeValue,
    type MissingTime,
} from '../../../lib/dateTimeInput';
import { ACCESS_EVENTS, AUDIT_EVENTS, type LogFilter, type LogKind } from '../../../lib/logQuery';
import { useMe } from '../../../session/session';

/** The target types of the audit log that the filter offers. */
const TARGET_TYPES = [
    'user',
    'group',
    'session',
    'api_key',
    'file',
    'file_request',
    'storage_backend',
    'blob',
    'settings',
];

/** Returns the instant of v as RFC 3339 in UTC, '' for an empty value, or null when it cannot be read. */
function instantOf(v: DateTimeValue, timeZone: string, missing: MissingTime): string | null {
    const at = readDateTime(v, timeZone, missing);
    if (at === 'empty') {
        return '';
    }
    if (typeof at === 'string') {
        return null;
    }
    return at.toISOString().replace(/\.\d{3}Z$/, 'Z');
}

/** The events of kind grouped by the part of their names before the dot. */
function eventGroups(kind: LogKind): [string, string[]][] {
    const groups = new Map<string, string[]>();
    for (const e of kind === 'audit' ? AUDIT_EVENTS : ACCESS_EVENTS) {
        const prefix = e.slice(0, e.indexOf('.'));
        groups.set(prefix, [...(groups.get(prefix) ?? []), e]);
    }
    return [...groups];
}

/**
 * The filter of the log screen: the period in the time zone of the user,
 * the events, the IP address or network, the file and the file request,
 * and for the audit log the result, the actor and the target. It applies
 * only when submitted.
 */
export function LogFilterPanel({
    kind,
    value,
    onApply,
}: {
    kind: LogKind;
    value: LogFilter;
    onApply: (filter: LogFilter) => void;
}) {
    const { t } = useTranslation();
    const me = useMe();
    const zone = me.timezone;
    const [draft, setDraft] = useState<LogFilter>(value);
    const [from, setFrom] = useState<DateTimeValue>(value.from ? dateTimeValueOf(value.from, zone) : EMPTY_DATE_TIME);
    const [to, setTo] = useState<DateTimeValue>(value.to ? dateTimeValueOf(value.to, zone) : EMPTY_DATE_TIME);
    const [errors, setErrors] = useState<{ from?: string; to?: string }>({});
    // Open at first when events are chosen; the user opens and closes it after that.
    const [eventsOpen] = useState(value.events.length > 0);
    const set = (patch: Partial<LogFilter>) => setDraft(d => ({ ...d, ...patch }));
    const idOnly = (s: string) => s.replace(/\D/g, '');

    const submit = (e: FormEvent) => {
        e.preventDefault();
        const fromAt = instantOf(from, zone, 'start');
        const toAt = instantOf(to, zone, 'end');
        const problems = {
            from: fromAt === null ? t('logs.filter.timeInvalid') : undefined,
            to:
                toAt === null
                    ? t('logs.filter.timeInvalid')
                    : fromAt && toAt && toAt < fromAt
                      ? t('logs.filter.toBeforeFrom')
                      : undefined,
        };
        setErrors(problems);
        if (problems.from || problems.to || fromAt === null || toAt === null) {
            return;
        }
        onApply({ ...draft, from: fromAt, to: toAt, ip: draft.ip.trim(), actor: draft.actor.trim() });
    };

    const clear = () => {
        setDraft({
            ...value,
            from: '',
            to: '',
            events: [],
            ip: '',
            fileId: '',
            requestId: '',
            result: '',
            actor: '',
            targetType: '',
            targetId: '',
        });
        setFrom(EMPTY_DATE_TIME);
        setTo(EMPTY_DATE_TIME);
        setErrors({});
    };

    return (
        <form noValidate onSubmit={submit} className={`mb-6 space-y-4 p-4 ${CARD}`} aria-label={t('logs.filter.label')}>
            <div className='grid gap-4 xl:grid-cols-2'>
                <DateTimeField
                    legend={t('logs.filter.from')}
                    value={from}
                    onChange={setFrom}
                    timeZone={zone}
                    error={errors.from}
                    missingTime='start'
                />
                <DateTimeField
                    legend={t('logs.filter.to')}
                    value={to}
                    onChange={setTo}
                    timeZone={zone}
                    error={errors.to}
                />
            </div>
            <div className='grid gap-4 sm:grid-cols-2 lg:grid-cols-3'>
                <TextField
                    label={t('logs.filter.ip')}
                    description={t('logs.filter.ipHelp')}
                    spellCheck={false}
                    autoCapitalize='none'
                    autoComplete='off'
                    value={draft.ip}
                    onChange={e => set({ ip: e.currentTarget.value })}
                />
                <TextField
                    label={t('logs.filter.fileId')}
                    inputMode='numeric'
                    autoComplete='off'
                    value={draft.fileId}
                    onChange={e => set({ fileId: idOnly(e.currentTarget.value) })}
                />
                <TextField
                    label={t('logs.filter.requestId')}
                    inputMode='numeric'
                    autoComplete='off'
                    value={draft.requestId}
                    onChange={e => set({ requestId: idOnly(e.currentTarget.value) })}
                />
                {kind === 'audit' && (
                    <>
                        <SelectField
                            label={t('logs.result')}
                            value={draft.result}
                            onChange={e => set({ result: e.currentTarget.value as LogFilter['result'] })}
                        >
                            <option value=''>{t('logs.filter.any')}</option>
                            <option value='success'>{t('logs.results.success')}</option>
                            <option value='failure'>{t('logs.results.failure')}</option>
                        </SelectField>
                        <TextField
                            label={t('logs.filter.actor')}
                            description={t('logs.filter.actorHelp')}
                            type='text'
                            inputMode='email'
                            spellCheck={false}
                            autoCapitalize='none'
                            autoComplete='off'
                            value={draft.actor}
                            onChange={e => set({ actor: e.currentTarget.value })}
                        />
                        <div className='flex gap-2'>
                            <SelectField
                                label={t('logs.filter.targetType')}
                                fieldClassName='min-w-0 flex-1'
                                value={draft.targetType}
                                onChange={e => set({ targetType: e.currentTarget.value })}
                            >
                                <option value=''>{t('logs.filter.any')}</option>
                                {TARGET_TYPES.map(type => (
                                    <option key={type} value={type}>
                                        {type}
                                    </option>
                                ))}
                            </SelectField>
                            <TextField
                                label={t('logs.filter.targetId')}
                                fieldClassName='w-28'
                                inputMode='numeric'
                                autoComplete='off'
                                value={draft.targetId}
                                onChange={e => set({ targetId: idOnly(e.currentTarget.value) })}
                            />
                        </div>
                    </>
                )}
            </div>
            <details open={eventsOpen}>
                <summary className='cursor-pointer text-sm font-medium'>
                    {t('logs.filter.events', { count: draft.events.length })}
                </summary>
                <div className='mt-3 grid gap-x-6 gap-y-3 sm:grid-cols-2 lg:grid-cols-3'>
                    {eventGroups(kind).map(([prefix, events]) => (
                        <fieldset key={prefix}>
                            <legend className='mb-1 font-mono text-xs text-muted'>{prefix}</legend>
                            <div className='space-y-1'>
                                {events.map(ev => (
                                    <Checkbox
                                        key={ev}
                                        label={<span className='font-mono text-xs'>{ev}</span>}
                                        checked={draft.events.includes(ev)}
                                        onChange={e =>
                                            set({
                                                events: e.currentTarget.checked
                                                    ? [...draft.events, ev]
                                                    : draft.events.filter(x => x !== ev),
                                            })
                                        }
                                    />
                                ))}
                            </div>
                        </fieldset>
                    ))}
                </div>
            </details>
            <div className='flex flex-wrap gap-2'>
                <Button type='submit' variant='primary' icon='filter_alt'>
                    {t('logs.filter.apply')}
                </Button>
                <Button onClick={clear}>{t('logs.filter.clear')}</Button>
            </div>
        </form>
    );
}
