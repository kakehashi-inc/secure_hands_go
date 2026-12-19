import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Link, useNavigate, useSearchParams } from 'react-router';
import { api } from '../../../api/client';
import type { AccessLogPage, AuditLogPage } from '../../../api/types';
import { Button } from '../../../components/Button';
import { EmptyState } from '../../../components/EmptyState';
import { LoadError, Skeleton } from '../../../components/Loading';
import { Menu } from '../../../components/Menu';
import { PageHeader } from '../../../components/PageHeader';
import { Pager, useCursorPages } from '../../../components/Pager';
import { TAB_LIST, tabClass } from '../../../components/styles';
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
import { ExportMenu } from './ExportMenu';
import { LogFilterPanel } from './LogFilterPanel';
import { LogPurgeDialog } from './LogPurgeDialog';
import { AccessLogList, AuditLogList } from './LogTables';

/** A page of either log. */
type LogPage = { kind: 'audit'; page: AuditLogPage } | { kind: 'access'; page: AccessLogPage };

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
    const navigate = useNavigate();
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
                    <Menu
                        label={t('common.moreActions')}
                        items={[
                            {
                                label: t('page.privacy'),
                                icon: 'person_search',
                                onSelect: () => void navigate('/admin/logs/privacy'),
                            },
                            ...(isAdmin(me)
                                ? [
                                      {
                                          label: t('logs.purge.open'),
                                          icon: 'delete_sweep',
                                          danger: true,
                                          onSelect: () => setPurging(true),
                                      },
                                  ]
                                : []),
                        ]}
                    />
                }
            />
            <div className='mb-4 flex flex-wrap items-center justify-between gap-x-6 gap-y-3'>
                <nav aria-label={t('logs.kindsLabel')}>
                    <ul className={TAB_LIST}>
                        {(['audit', 'access'] as const).map(k => (
                            <li key={k} className='flex'>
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
                <div className='flex flex-wrap items-center gap-2'>
                    <p className='mr-2 text-sm text-muted' role='status'>
                        {shown?.page.total !== undefined &&
                            t('logs.total', { count: formatNumber(shown.page.total, i18n.language) })}
                    </p>
                    <ExportMenu kind={kind} filter={filter} />
                    <Button icon='refresh' busy={loading} onClick={reload}>
                        {t('logs.refresh')}
                    </Button>
                </div>
            </div>
            <LogFilterPanel key={filterKey} kind={kind} value={filter} onApply={next => apply(next)} />
            {error !== undefined && !loading && <LoadError error={error} retry={reload} />}
            {shown === undefined && error === undefined && <Skeleton lines={6} />}
            {shown !== undefined &&
                (shown.page.items.length === 0 ? (
                    <EmptyState>{hasLogFilter(kind, filter) ? t('logs.noMatch') : t('logs.empty')}</EmptyState>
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
