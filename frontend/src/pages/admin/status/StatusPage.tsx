import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import type { TFunction } from 'i18next';
import { api } from '../../../api/client';
import type { SystemStatus } from '../../../api/types';
import { Badge } from '../../../components/Badge';
import { Button } from '../../../components/Button';
import { DataList } from '../../../components/DataList';
import { Disclosure } from '../../../components/Disclosure';
import { Info, InfoList } from '../../../components/InfoList';
import { InlineAlert } from '../../../components/InlineAlert';
import { LoadError, Skeleton } from '../../../components/Loading';
import { PageHeader, Section } from '../../../components/PageHeader';
import { DetailTime } from '../../../components/TimeText';
import { useDocumentTitle } from '../../../hooks/useDocumentTitle';
import { useManualQuery } from '../../../hooks/useManualQuery';
import { formatBytes, formatDuration, formatListDate, formatNumber } from '../../../i18n/format';
import { useMe } from '../../../session/session';

/** The kinds of log files, in the order shown. */
const LOG_KINDS = ['app', 'error', 'auth', 'access', 'audit'] as const;

type Warning = SystemStatus['warnings'][number];

/** The sentence of a warning of the status, with its values. */
function warningText(t: TFunction, w: Warning, lang: string): string {
    const p = (w.params ?? {}) as Record<string, unknown>;
    const num = (v: unknown) => formatNumber(typeof v === 'number' ? v : 0, lang);
    const list = (v: unknown) => (Array.isArray(v) ? v.map(String).join(', ') : '');
    switch (w.code) {
        case 'low_disk':
            return t('status.warnings.low_disk', {
                free: formatBytes(typeof p.free_bytes === 'number' ? p.free_bytes : 0, lang),
                min: formatBytes(typeof p.min_free_bytes === 'number' ? p.min_free_bytes : 0, lang),
            });
        case 'plain_blobs':
        case 'garbage_failing':
        case 'requests_stopped_by_policy':
            return t(`status.warnings.${w.code}`, { count: num(p.count) });
        case 'restart_pending':
            return t('status.warnings.restart_pending', { keys: list(p.keys) });
        case 'no_active_admin':
            return t('status.warnings.no_active_admin', { command: typeof p.command === 'string' ? p.command : '' });
        case 'log_write_failed':
            return t('status.warnings.log_write_failed', { kinds: list(p.kinds) });
        case 'public_url_not_https':
            return t('status.warnings.public_url_not_https');
    }
}

/** A list of names and values; a wide one puts two of them on a line. */
function Facts({ rows, wide }: { rows: [string, ReactNode][]; wide?: boolean }) {
    return (
        <InfoList wide={wide}>
            {rows.map(([k, v]) => (
                <Info key={k} label={k}>
                    {v}
                </Info>
            ))}
        </InfoList>
    );
}

/** The status that was collected: the warnings, then what needs attention first, in two columns. */
function StatusView({ status }: { status: SystemStatus }) {
    const { t, i18n } = useTranslation();
    const me = useMe();
    const lang = i18n.language;
    const num = (n: number) => formatNumber(n, lang);
    const bytes = (n: number) => formatBytes(n, lang);
    const https = !status.warnings.some(w => w.code === 'public_url_not_https');
    const s = status.server;
    const c = status.counts;
    const m = status.mail;
    const days = status.transfer.last_30_days;
    return (
        <div className='space-y-6'>
            {status.warnings.length > 0 && (
                <InlineAlert tone='warning'>
                    <ul className='list-disc space-y-1 pl-4'>
                        {status.warnings.map(w => (
                            <li key={w.code}>{warningText(t, w, lang)}</li>
                        ))}
                    </ul>
                </InlineAlert>
            )}
            <div className='grid items-start gap-6 xl:grid-cols-2'>
                <Section title={t('status.resources')}>
                    <Facts
                        rows={[
                            [
                                t('status.diskFree'),
                                t('status.ofTotal', {
                                    value: bytes(status.disk.free_bytes),
                                    total: bytes(status.disk.total_bytes),
                                }),
                            ],
                            [t('status.minFree'), bytes(status.disk.min_free_bytes)],
                            [t('status.dbSize'), bytes(status.disk.db_bytes)],
                            [t('status.memoryTotal'), bytes(status.memory.total_bytes)],
                            [t('status.memoryHeap'), bytes(status.memory.heap_objects_bytes)],
                        ]}
                    />
                </Section>
                <Section title={t('status.storage')} description={t('status.storageS3Note')}>
                    <DataList
                        inset
                        caption={t('status.storage')}
                        rows={status.storage}
                        rowKey={b => b.id}
                        columns={[
                            {
                                key: 'name',
                                header: t('adminStorage.name'),
                                cell: b => (
                                    <span className='flex flex-wrap items-center gap-2'>
                                        <span className='wrap-anywhere'>{b.name}</span>
                                        {b.is_upload_target && <Badge tone='accent'>{t('adminStorage.target')}</Badge>}
                                    </span>
                                ),
                            },
                            {
                                key: 'kind',
                                header: t('adminStorage.kind'),
                                cell: b => (b.kind === 'local' ? t('adminStorage.local') : 'S3'),
                                className: 'whitespace-nowrap',
                            },
                            { key: 'blobs', header: t('adminStorage.blobs'), cell: b => num(b.blob_count) },
                            { key: 'bytes', header: t('adminStorage.stored'), cell: b => bytes(b.stored_bytes) },
                        ]}
                    />
                </Section>
                <div className='xl:col-span-2'>
                    <Section title={t('status.transfer')} description={t('status.transferHelp')}>
                        <Facts
                            wide
                            rows={[
                                [t('status.downloads'), num(status.transfer.all_time.downloads)],
                                [t('status.bytesSent'), bytes(status.transfer.all_time.bytes_sent)],
                                [t('status.uploads'), num(status.transfer.all_time.uploads)],
                                [t('status.bytesReceived'), bytes(status.transfer.all_time.bytes_received)],
                                [t('status.requestUploads'), num(status.transfer.all_time.request_uploads)],
                            ]}
                        />
                        <Disclosure title={t('status.last30Days')}>
                            <DataList
                                inset
                                tableFrom='wide'
                                caption={t('status.last30Days')}
                                rows={[...days].reverse()}
                                rowKey={d => d.start}
                                columns={[
                                    {
                                        key: 'day',
                                        header: t('status.day'),
                                        cell: d => formatListDate(d.start, me.timezone),
                                        className: 'whitespace-nowrap',
                                    },
                                    { key: 'downloads', header: t('status.downloads'), cell: d => num(d.downloads) },
                                    { key: 'sent', header: t('status.bytesSent'), cell: d => bytes(d.bytes_sent) },
                                    { key: 'uploads', header: t('status.uploads'), cell: d => num(d.uploads) },
                                    {
                                        key: 'received',
                                        header: t('status.bytesReceived'),
                                        cell: d => bytes(d.bytes_received),
                                    },
                                    {
                                        key: 'requests',
                                        header: t('status.requestUploads'),
                                        cell: d => num(d.request_uploads),
                                    },
                                ]}
                            />
                        </Disclosure>
                    </Section>
                </div>
                <div className='xl:col-span-2'>
                    <Section title={t('status.counts')}>
                        <Facts
                            wide
                            rows={[
                                [t('status.users'), num(c.users)],
                                [t('status.groups'), num(c.groups)],
                                [t('status.userFiles'), num(c.user_files)],
                                [t('status.groupFiles'), num(c.group_files)],
                                [t('status.sharedFiles'), num(c.shared_files)],
                                [t('status.receivedFiles'), num(c.received_files)],
                                [t('status.totalFileBytes'), bytes(c.total_file_bytes)],
                                [t('status.requestsAccepting'), num(c.requests_accepting)],
                                [t('status.requestsStopped'), num(c.requests_stopped)],
                                [t('status.plainBlobs'), num(c.plain_blobs)],
                                [
                                    t('status.garbage'),
                                    t('status.garbageValue', {
                                        count: num(c.garbage),
                                        failing: num(c.garbage_failing),
                                    }),
                                ],
                            ]}
                        />
                    </Section>
                </div>
                <div className='space-y-6'>
                    <Section title={t('status.mail')}>
                        <Facts
                            rows={[
                                [t('status.mailConfigured'), m.configured ? t('status.yes') : t('status.no')],
                                [t('status.mailSent'), num(m.sent)],
                                [t('status.mailFailed'), num(m.failed)],
                                [
                                    t('status.mailLastFailure'),
                                    m.last_failure_at === null ? (
                                        t('common.none')
                                    ) : (
                                        <span key='mail'>
                                            <DetailTime value={m.last_failure_at} timeZone={me.timezone} />
                                            {m.last_failure_step !== null && ` (${m.last_failure_step})`}
                                        </span>
                                    ),
                                ],
                            ]}
                        />
                    </Section>
                    <Section title={t('status.server')}>
                        <Facts
                            rows={[
                                [t('status.version'), s.version],
                                [t('status.goVersion'), s.go_version],
                                [t('status.sqliteVersion'), s.sqlite_version],
                                [t('status.platform'), `${s.os}/${s.arch}`],
                                [
                                    t('status.startedAt'),
                                    <DetailTime key='started' value={s.started_at} timeZone={me.timezone} />,
                                ],
                                [t('status.uptime'), formatDuration(s.uptime_seconds, lang) ?? t('status.underMinute')],
                                [t('status.https'), https ? t('status.yes') : t('status.no')],
                            ]}
                        />
                    </Section>
                </div>
                <Section title={t('status.logFiles')} description={t('status.logFilesHelp')}>
                    <DataList
                        inset
                        caption={t('status.logFiles')}
                        rows={LOG_KINDS.map(kind => ({
                            kind,
                            ...(status.log_files[kind] ?? { dropped: 0, last_failure_at: null }),
                        }))}
                        rowKey={r => r.kind}
                        columns={[
                            {
                                key: 'kind',
                                header: t('status.logKind'),
                                cell: r => <span className='font-mono'>{r.kind}</span>,
                            },
                            { key: 'dropped', header: t('status.logDropped'), cell: r => num(r.dropped) },
                            {
                                key: 'last',
                                header: t('status.logLastFailure'),
                                cell: r =>
                                    r.last_failure_at === null ? (
                                        t('common.none')
                                    ) : (
                                        <DetailTime value={r.last_failure_at} timeZone={me.timezone} />
                                    ),
                            },
                        ]}
                    />
                </Section>
            </div>
        </div>
    );
}

/**
 * /admin/status: the state of the server, collected when the page opens and
 * when "Reload" is pressed, never by itself. The time of the collection is
 * shown in the time zone of the user.
 */
export function StatusPage() {
    const { t } = useTranslation();
    useDocumentTitle(t('page.status'));
    const me = useMe();
    const { data, error, loading, reload } = useManualQuery('status', signal =>
        api<SystemStatus>('/system/status', { signal })
    );
    return (
        <>
            <PageHeader
                title={t('page.status')}
                description={
                    data !== undefined ? (
                        <>
                            {t('status.collectedAt')} <DetailTime value={data.collected_at} timeZone={me.timezone} />
                        </>
                    ) : undefined
                }
                actions={
                    <Button icon='refresh' busy={loading} onClick={reload}>
                        {t('status.reload')}
                    </Button>
                }
            />
            {error !== undefined && !loading && <LoadError error={error} retry={reload} />}
            {data === undefined && error === undefined && <Skeleton lines={8} />}
            {data !== undefined && <StatusView status={data} />}
        </>
    );
}
