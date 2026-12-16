import { useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import { api } from '../../../api/client';
import type { PrivacyRequest, PrivacyResult } from '../../../api/types';
import { Button } from '../../../components/Button';
import { DateTimeField } from '../../../components/DateTimeField';
import { Checkbox, RadioGroup, TextField } from '../../../components/Field';
import { InlineAlert } from '../../../components/InlineAlert';
import { LoadError, Skeleton } from '../../../components/Loading';
import { PageHeader, Section } from '../../../components/PageHeader';
import { ConfirmDialog } from '../../../components/ConfirmDialog';
import { EmptyState } from '../../../components/EmptyState';
import { TEXT_LINK } from '../../../components/styles';
import { useToast } from '../../../components/Toast';
import { useDocumentTitle } from '../../../hooks/useDocumentTitle';
import { useManualQuery } from '../../../hooks/useManualQuery';
import { formatNumber } from '../../../i18n/format';
import { EMPTY_DATE_TIME, readDateTime, type DateTimeValue } from '../../../lib/dateTimeInput';
import { errorMessage, fieldErrors } from '../../../lib/errors';
import { ACCESS_EVENTS, EMPTY_LOG_FILTER, writeLogFilter, type LogFilter, type LogKind } from '../../../lib/logQuery';
import { isAdmin, useMe } from '../../../session/session';
import { ExportButtons, readLogPage } from './LogsPage';
import { AccessLogList, AuditLogList } from './LogTables';

/** The conditions of a request, as RFC 3339 times and IDs. */
interface Conditions {
    from: string;
    to: string;
    ip: string;
    fileId: string;
    requestId: string;
    events: string[];
}

/**
 * The log filter that selects the records of conditions in a log: in the
 * access log all conditions, in the audit log the period and the IP address.
 */
function filterOf(kind: LogKind, c: Conditions): LogFilter {
    return kind === 'access'
        ? {
              ...EMPTY_LOG_FILTER,
              from: c.from,
              to: c.to,
              ip: c.ip,
              fileId: c.fileId,
              requestId: c.requestId,
              events: c.events,
          }
        : { ...EMPTY_LOG_FILTER, from: c.from, to: c.to, ip: c.ip };
}

/** The body of POST /logs/access/anonymize and /delete for conditions. */
function requestBody(c: Conditions, ipMode: 'none' | 'truncated', dryRun: boolean): PrivacyRequest {
    const body: PrivacyRequest = { from: c.from, to: c.to, ip_mode: ipMode, dry_run: dryRun };
    if (c.ip !== '') {
        body.ip = c.ip;
    }
    if (c.fileId !== '') {
        body.file_id = Number(c.fileId);
    }
    if (c.requestId !== '') {
        body.file_request_id = Number(c.requestId);
    }
    if (c.events.length > 0) {
        body.events = c.events;
    }
    return body;
}

/** The first page of up to 100 records that the conditions select in a log, with their export. */
function Matches({ kind, conditions }: { kind: LogKind; conditions: Conditions }) {
    const { t, i18n } = useTranslation();
    const filter = filterOf(kind, conditions);
    const { data, error, loading, reload } = useManualQuery(JSON.stringify([kind, conditions]), signal =>
        readLogPage(kind, filter, undefined, signal)
    );
    return (
        <Section
            title={t(`logs.kinds.${kind}`)}
            description={
                data?.page.total !== undefined
                    ? t('logs.total', { count: formatNumber(data.page.total, i18n.language) })
                    : undefined
            }
            actions={<ExportButtons kind={kind} filter={filter} />}
        >
            {error !== undefined && !loading && <LoadError error={error} retry={reload} />}
            {data === undefined && error === undefined && <Skeleton />}
            {data !== undefined &&
                (data.page.items.length === 0 ? (
                    <EmptyState icon='search_off'>{t('logs.noMatch')}</EmptyState>
                ) : data.kind === 'audit' ? (
                    <AuditLogList rows={data.page.items} caption={t('logs.kinds.audit')} />
                ) : (
                    <AccessLogList rows={data.page.items} caption={t('logs.kinds.access')} />
                ))}
            {data?.page.next_cursor && (
                <p className='text-xs text-muted'>
                    {t('privacy.morePages')}{' '}
                    <Link to={`/admin/logs?${String(writeLogFilter(kind, filter))}`} className={TEXT_LINK}>
                        {t('privacy.openInLogs')}
                    </Link>
                </p>
            )}
        </Section>
    );
}

/** What an anonymization or deletion waits for the administrator to confirm. */
interface PendingChange {
    operation: 'anonymize' | 'delete';
    matched: PrivacyResult['matched'];
}

/**
 * /admin/logs/privacy: the handling of a request of a person about the
 * records of their IP address, for administrators and holders of
 * logs.view. The period and at least one of an IP address or network, a
 * file and a file request select the records; the access log and, with an
 * IP address, the audit log show them with their export. Administrators
 * can then anonymize them or delete the access records, after a preview of
 * how many records of the access log, the audit log and the uploads
 * change. The log files on the server are not changed.
 */
export function PrivacyRequestPage() {
    const { t, i18n } = useTranslation();
    useDocumentTitle(t('page.privacy'));
    const me = useMe();
    const toast = useToast();
    const zone = me.timezone;
    const [from, setFrom] = useState<DateTimeValue>(EMPTY_DATE_TIME);
    const [to, setTo] = useState<DateTimeValue>(EMPTY_DATE_TIME);
    const [ip, setIp] = useState('');
    const [fileId, setFileId] = useState('');
    const [requestId, setRequestId] = useState('');
    const [events, setEvents] = useState<string[]>([]);
    const [errors, setErrors] = useState<Record<string, string | undefined>>({});
    const [conditions, setConditions] = useState<Conditions | null>(null);
    const [ipMode, setIpMode] = useState<'none' | 'truncated'>('none');
    const [pending, setPending] = useState<PendingChange | null>(null);
    const [actionError, setActionError] = useState<string | null>(null);
    const [previewing, setPreviewing] = useState<'anonymize' | 'delete' | null>(null);
    const [generation, setGeneration] = useState(0);

    const search = (e: FormEvent) => {
        e.preventDefault();
        const fromAt = readDateTime(from, zone, 'start');
        const toAt = readDateTime(to, zone, 'end');
        const problems: Record<string, string | undefined> = {
            from:
                fromAt === 'empty'
                    ? t('validation.required')
                    : typeof fromAt === 'string'
                      ? t('logs.filter.timeInvalid')
                      : undefined,
            to:
                toAt === 'empty'
                    ? t('validation.required')
                    : typeof toAt === 'string'
                      ? t('logs.filter.timeInvalid')
                      : typeof fromAt !== 'string' && toAt < fromAt
                        ? t('logs.filter.toBeforeFrom')
                        : undefined,
            target: ip.trim() === '' && fileId === '' && requestId === '' ? t('privacy.targetRequired') : undefined,
        };
        setErrors(problems);
        setActionError(null);
        if (Object.values(problems).some(Boolean) || typeof fromAt === 'string' || typeof toAt === 'string') {
            return;
        }
        const iso = (d: Date) => d.toISOString().replace(/\.\d{3}Z$/, 'Z');
        setConditions({ from: iso(fromAt), to: iso(toAt), ip: ip.trim(), fileId, requestId, events });
        setGeneration(g => g + 1);
    };

    const preview = async (operation: 'anonymize' | 'delete') => {
        if (conditions === null) {
            return;
        }
        setActionError(null);
        setPreviewing(operation);
        try {
            const res = await api<PrivacyResult>(`/logs/access/${operation}`, {
                method: 'POST',
                body: requestBody(conditions, ipMode, true),
            });
            setPending({ operation, matched: res.matched });
        } catch (err) {
            const fields = fieldErrors(t, err);
            setActionError(Object.keys(fields).length > 0 ? Object.values(fields).join(' ') : errorMessage(t, err));
        } finally {
            setPreviewing(null);
        }
    };

    const idOnly = (s: string) => s.replace(/\D/g, '');
    const count = (n: number) => formatNumber(n, i18n.language);
    return (
        <>
            <p className='mb-2 text-sm'>
                <Link to='/admin/logs' className={TEXT_LINK}>
                    {t('privacy.backToLogs')}
                </Link>
            </p>
            <PageHeader title={t('page.privacy')} description={t('privacy.description')} />
            <InlineAlert className='mb-6'>{t('privacy.logFilesNote')}</InlineAlert>
            <Section title={t('privacy.conditions')}>
                <form noValidate onSubmit={search} className='space-y-4'>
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
                    <fieldset>
                        <legend className='mb-1 text-sm font-medium text-ink'>{t('privacy.target')}</legend>
                        <p className='mb-2 text-xs text-muted'>{t('privacy.targetHelp')}</p>
                        <div className='grid gap-4 sm:grid-cols-3'>
                            <TextField
                                label={t('logs.filter.ip')}
                                description={t('logs.filter.ipHelp')}
                                spellCheck={false}
                                autoCapitalize='none'
                                autoComplete='off'
                                value={ip}
                                onChange={e => setIp(e.currentTarget.value)}
                            />
                            <TextField
                                label={t('logs.filter.fileId')}
                                inputMode='numeric'
                                autoComplete='off'
                                value={fileId}
                                onChange={e => setFileId(idOnly(e.currentTarget.value))}
                            />
                            <TextField
                                label={t('logs.filter.requestId')}
                                inputMode='numeric'
                                autoComplete='off'
                                value={requestId}
                                onChange={e => setRequestId(idOnly(e.currentTarget.value))}
                            />
                        </div>
                        {errors.target && <p className='mt-1 text-xs font-medium text-danger'>{errors.target}</p>}
                    </fieldset>
                    <fieldset>
                        <legend className='mb-1 text-sm font-medium text-ink'>{t('privacy.events')}</legend>
                        <div className='flex flex-wrap gap-x-5 gap-y-1'>
                            {ACCESS_EVENTS.map(ev => (
                                <Checkbox
                                    key={ev}
                                    label={<span className='font-mono text-xs'>{ev}</span>}
                                    checked={events.includes(ev)}
                                    onChange={e =>
                                        setEvents(
                                            e.currentTarget.checked ? [...events, ev] : events.filter(x => x !== ev)
                                        )
                                    }
                                />
                            ))}
                        </div>
                    </fieldset>
                    <Button type='submit' variant='primary' icon='search'>
                        {t('privacy.search')}
                    </Button>
                </form>
            </Section>
            {conditions !== null && (
                <div key={generation} className='mt-6 space-y-6'>
                    <Matches kind='access' conditions={conditions} />
                    {conditions.ip !== '' && <Matches kind='audit' conditions={conditions} />}
                    {isAdmin(me) && (
                        <Section title={t('privacy.change')} description={t('privacy.changeHelp')} danger>
                            <RadioGroup
                                legend={t('privacy.ipMode')}
                                name='privacy-ip-mode'
                                value={ipMode}
                                onChange={setIpMode}
                                options={[
                                    { value: 'none', label: t('privacy.ipModeNone') },
                                    { value: 'truncated', label: t('privacy.ipModeTruncated') },
                                ]}
                            />
                            <div className='flex flex-wrap gap-2'>
                                <Button
                                    busy={previewing === 'anonymize'}
                                    disabled={previewing !== null}
                                    onClick={() => void preview('anonymize')}
                                >
                                    {t('privacy.anonymize')}
                                </Button>
                                <Button
                                    variant='danger'
                                    busy={previewing === 'delete'}
                                    disabled={previewing !== null}
                                    onClick={() => void preview('delete')}
                                >
                                    {t('privacy.delete')}
                                </Button>
                            </div>
                            {actionError !== null && (
                                <InlineAlert tone='danger' live>
                                    {actionError}
                                </InlineAlert>
                            )}
                        </Section>
                    )}
                </div>
            )}
            <ConfirmDialog
                open={pending !== null}
                title={pending?.operation === 'delete' ? t('privacy.deleteTitle') : t('privacy.anonymizeTitle')}
                confirmLabel={pending?.operation === 'delete' ? t('privacy.delete') : t('privacy.anonymize')}
                danger
                onClose={() => setPending(null)}
                onConfirm={async () => {
                    if (pending === null || conditions === null) {
                        return;
                    }
                    const res = await api<PrivacyResult>(`/logs/access/${pending.operation}`, {
                        method: 'POST',
                        body: requestBody(conditions, ipMode, false),
                    });
                    toast.success(
                        t('privacy.done', {
                            access: count(res.matched.access_logs),
                            audit: count(res.matched.audit_logs),
                            uploads: count(res.matched.upload_sessions),
                        })
                    );
                    setGeneration(g => g + 1);
                }}
            >
                <p>{pending?.operation === 'delete' ? t('privacy.deleteConfirm') : t('privacy.anonymizeConfirm')}</p>
                {pending !== null && (
                    <ul className='mt-2 list-disc space-y-1 pl-5'>
                        <li>{t('privacy.matchedAccess', { count: count(pending.matched.access_logs) })}</li>
                        <li>{t('privacy.matchedAudit', { count: count(pending.matched.audit_logs) })}</li>
                        <li>{t('privacy.matchedUploads', { count: count(pending.matched.upload_sessions) })}</li>
                    </ul>
                )}
            </ConfirmDialog>
        </>
    );
}
