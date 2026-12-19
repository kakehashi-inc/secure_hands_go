import { useId, useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { Button } from '../../../components/Button';
import { Disclosure } from '../../../components/Disclosure';
import { Checkbox, SelectField, TextField } from '../../../components/Field';
import { Icon } from '../../../components/Icon';
import { CARD } from '../../../components/styles';
import {
    EMPTY_DATE_TIME,
    dateTimeValueOf,
    readDateTime,
    type DateTimeValue,
    type MissingTime,
} from '../../../lib/dateTimeInput';
import { ACCESS_EVENTS, AUDIT_EVENTS, hasLogFilter, type LogFilter, type LogKind } from '../../../lib/logQuery';
import { useMe } from '../../../session/session';
import { PeriodFields } from './PeriodFields';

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

/** Returns how many conditions besides the period filter has for kind. */
function conditionCount(kind: LogKind, f: LogFilter): number {
    const shared = [f.ip, f.fileId, f.requestId, f.events.length > 0 ? 'events' : ''];
    const audit = kind === 'audit' ? [f.result, f.actor, f.targetType, f.targetId] : [];
    return [...shared, ...audit].filter(v => v !== '').length;
}

/**
 * The filter of the log screen: the period in the time zone of the user in
 * one line, and folded the events, the IP address or network, the file and
 * the file request, and for the audit log the result, the actor and the
 * target. It applies only when submitted.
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
    const panelId = useId();
    const [open, setOpen] = useState(false);
    const count = conditionCount(kind, draft);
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

    const clear = () =>
        onApply({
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

    return (
        <form noValidate onSubmit={submit} className='mb-6 space-y-4' aria-label={t('logs.filter.label')}>
            <div className='flex flex-wrap items-start gap-x-4 gap-y-3'>
                <div className='min-w-0 grow basis-160'>
                    <PeriodFields from={from} to={to} onFrom={setFrom} onTo={setTo} timeZone={zone} errors={errors} />
                </div>
                <div className='flex flex-wrap gap-2'>
                    <Button aria-expanded={open} aria-controls={panelId} onClick={() => setOpen(o => !o)}>
                        {count === 0 ? t('logs.filter.more') : t('logs.filter.moreCount', { count })}
                        <Icon name={open ? 'expand_less' : 'expand_more'} className='text-xl' />
                    </Button>
                    <Button type='submit' variant='primary'>
                        {t('logs.filter.apply')}
                    </Button>
                    {hasLogFilter(kind, value) && (
                        <Button variant='ghost' onClick={clear}>
                            {t('logs.filter.clear')}
                        </Button>
                    )}
                </div>
            </div>
            <div id={panelId} hidden={!open} className={`space-y-4 p-5 ${CARD}`}>
                <div className='grid gap-4 sm:grid-cols-2 xl:grid-cols-3'>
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
                </div>
                <Disclosure
                    defaultOpen={value.events.length > 0}
                    title={t('logs.filter.events', { count: draft.events.length })}
                >
                    <div className='grid gap-x-6 gap-y-3 sm:grid-cols-2 lg:grid-cols-3'>
                        {eventGroups(kind).map(([prefix, events]) => (
                            <fieldset key={prefix}>
                                <legend className='mb-1 font-mono text-sm text-muted'>{prefix}</legend>
                                <div className='space-y-1'>
                                    {events.map(ev => (
                                        <Checkbox
                                            key={ev}
                                            label={<span className='font-mono text-sm'>{ev}</span>}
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
                </Disclosure>
            </div>
        </form>
    );
}
