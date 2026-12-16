import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Link, useSearchParams } from 'react-router';
import { api } from '../../../api/client';
import type { AccessLogPage, AuditLogPage } from '../../../api/types';
import { Button, buttonClass } from '../../../components/Button';
import { EmptyState } from '../../../components/EmptyState';
import { InlineAlert } from '../../../components/InlineAlert';
import { LoadError, Skeleton } from '../../../components/Loading';
import { PageHeader } from '../../../components/PageHeader';
import { Pager, useCursorPages } from '../../../components/Pager';
import { FOCUS_RING } from '../../../components/styles';
import { useDocumentTitle } from '../../../hooks/useDocumentTitle';
import { useManualQuery } from '../../../hooks/useManualQuery';
import { formatNumber } from '../../../i18n/format';
import {
    LOG_PAGE_SIZE,
    hasLogFilter,
    logApiQuery,
    readLogFilter,
    readLogKind,
    writeLogFilter,
    type LogFilter,
    type LogKind,
} from '../../../lib/logQuery';
import { isAdmin, useMe } from '../../../session/session';
import { LogFilterPanel } from './LogFilterPanel';
import { LogPurgeDialog } from './LogPurgeDialog';
import { AccessLogList, AuditLogList } from './LogTables';
import { downloadLogExport, exportErrorMessage } from './logExport';

/** A page of either log. */
type LogPage = { kind: 'audit'; page: AuditLogPage } | { kind: 'access'; page: AccessLogPage };

function tabClass(active: boolean): string {
    return (
        `-mb-px inline-flex items-center border-b-2 px-3 py-2 text-sm font-medium whitespace-nowrap ${FOCUS_RING} ` +
        (active ? 'border-accent text-ink' : 'border-transparent text-muted hover:text-ink')
    );
}

/** The CSV and JSON export of the rows that the filter selects, with its error. */
export function ExportButtons({ kind, filter }: { kind: LogKind; filter: LogFilter }) {
    const { t } = useTranslation();
    const me = useMe();
    const [busy, setBusy] = useState<'csv' | 'json' | null>(null);
    const [error, setError] = useState<string | null>(null);
    const run = async (format: 'csv' | 'json') => {
        setBusy(format);
        setError(null);
        try {
            await downloadLogExport(kind, format, logApiQuery(kind, filter), me.timezone);
        } catch (err) {
            setError(exportErrorMessage(t, err));
        } finally {
            setBusy(null);
        }
    };
    return (
        <div className='space-y-2'>
            <div className='flex flex-wrap gap-2'>
                <Button
                    size='sm'
                    icon='download'
                    busy={busy === 'csv'}
                    disabled={busy !== null}
                    onClick={() => void run('csv')}
                >
                    {t('logs.exportCsv')}
                </Button>
                <Button
                    size='sm'
                    icon='download'
                    busy={busy === 'json'}
                    disabled={busy !== null}
                    onClick={() => void run('json')}
                >
                    {t('logs.exportJson')}
                </Button>
            </div>
            {error !== null && (
                <InlineAlert tone='danger' live>
                    {error}
                </InlineAlert>
            )}
        </div>
    );
}

/** Reads one page of the log kind that filter selects, with the number of matching rows. */
export function readLogPage(kind: LogKind, filter: LogFilter, cursor: string | undefined, signal: AbortSignal) {
    const query = { ...logApiQuery(kind, filter), cursor, limit: LOG_PAGE_SIZE, with_total: true };
    return kind === 'audit'
        ? api<AuditLogPage>('/logs/audit', { query, signal }).then(page => ({ kind, page }) as LogPage)
        : api<AccessLogPage>('/logs/access', { query, signal }).then(page => ({ kind, page }) as LogPage);
}

/**
 * /admin/logs: the audit log and the access log (?kind=audit|access) for
 * administrators and holders of logs.view, newest first, 100 rows a page.
 * The filter is in the query string; the list is read when the page, the
 * kind, the filter or the page of the list changes and when "Refresh" is
 * pressed, never by itself. The rows of the filter can be exported as CSV
 * or JSON, and administrators can delete records older than 30 days.
 */
export function LogsPage() {
    const { t, i18n } = useTranslation();
    useDocumentTitle(t('page.logs'));
    const me = useMe();
    const [params, setParams] = useSearchParams();
    const kind = readLogKind(params);
    const filter = readLogFilter(params);
    const filterKey = String(writeLogFilter(kind, filter));
    const pages = useCursorPages(filterKey);
    const [purging, setPurging] = useState(false);
    const { data, error, loading, reload } = useManualQuery(`${filterKey}\n${pages.cursor ?? ''}`, signal =>
        readLogPage(kind, filter, pages.cursor, signal)
    );
    const shown = data?.kind === kind ? data : undefined;
    const apply = (next: LogFilter, nextKind: LogKind = kind) => setParams(writeLogFilter(nextKind, next));

    return (
        <>
            <PageHeader
                title={t('page.logs')}
                description={t('logs.description')}
                actions={
                    <>
                        <Link to='/admin/logs/privacy' className={buttonClass('secondary', 'sm')}>
                            {t('page.privacy')}
                        </Link>
                        {isAdmin(me) && (
                            <Button size='sm' variant='danger' icon='delete_sweep' onClick={() => setPurging(true)}>
                                {t('logs.purge.open')}
                            </Button>
                        )}
                    </>
                }
            />
            <nav aria-label={t('logs.kindsLabel')} className='mb-4 overflow-x-auto border-b border-line'>
                <ul className='flex gap-2'>
                    {(['audit', 'access'] as const).map(k => (
                        <li key={k}>
                            <Link
                                to={`?${String(writeLogFilter(k, filter))}`}
                                className={tabClass(k === kind)}
                                aria-current={k === kind ? 'page' : undefined}
                            >
                                {t(`logs.kinds.${k}`)}
                            </Link>
                        </li>
                    ))}
                </ul>
            </nav>
            <LogFilterPanel key={filterKey} kind={kind} value={filter} onApply={next => apply(next)} />
            <div className='mb-3 flex flex-wrap items-center justify-between gap-3'>
                <p className='text-sm text-muted' role='status'>
                    {shown?.page.total !== undefined &&
                        t('logs.total', { count: formatNumber(shown.page.total, i18n.language) })}
                </p>
                <div className='flex flex-wrap items-center gap-2'>
                    <ExportButtons kind={kind} filter={filter} />
                    <Button size='sm' icon='refresh' busy={loading} onClick={reload}>
                        {t('logs.refresh')}
                    </Button>
                </div>
            </div>
            {error !== undefined && !loading && <LoadError error={error} retry={reload} />}
            {shown === undefined && error === undefined && <Skeleton lines={6} />}
            {shown !== undefined &&
                (shown.page.items.length === 0 ? (
                    <EmptyState icon='receipt_long'>
                        {hasLogFilter(kind, filter) ? t('logs.noMatch') : t('logs.empty')}
                    </EmptyState>
                ) : (
                    <>
                        {shown.kind === 'audit' ? (
                            <AuditLogList rows={shown.page.items} caption={t('logs.kinds.audit')} />
                        ) : (
                            <AccessLogList rows={shown.page.items} caption={t('logs.kinds.access')} />
                        )}
                        <Pager pages={pages} nextCursor={shown.page.next_cursor} />
                    </>
                ))}
            {purging && <LogPurgeDialog open kind={kind} onClose={() => setPurging(false)} onDone={reload} />}
        </>
    );
}
