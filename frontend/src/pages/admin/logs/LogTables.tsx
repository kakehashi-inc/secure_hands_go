import { Fragment } from 'react';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import type { AccessLogEntry, AuditLogEntry } from '../../../api/types';
import { Badge } from '../../../components/Badge';
import { DataList } from '../../../components/DataList';
import { TEXT_LINK } from '../../../components/styles';
import { formatLogDateTime } from '../../../i18n/format';
import { actorText, targetPath } from '../../../lib/logQuery';
import { isAdmin, useMe } from '../../../session/session';

interface LogListProps<T> {
    rows: readonly T[];
    caption: string;
    /** Without its own cards, for a list inside a card. */
    inset?: boolean;
}

/** The user agent of a record, cut to one line with the whole text as its title. */
function UserAgent({ value }: { value: string | null }) {
    if (value === null) {
        return <span className='text-muted'>-</span>;
    }
    return (
        <span title={value} className='line-clamp-2 text-sm wrap-anywhere'>
            {value}
        </span>
    );
}

/** The name of an event, such as request.upload_completed, which breaks after a dot or an underscore. */
function EventName({ name }: { name: string }) {
    return (
        <span className='font-mono text-sm'>
            {name.split(/(?<=[._])/).map((part, i) => (
                <Fragment key={i}>
                    {i > 0 && <wbr />}
                    {part}
                </Fragment>
            ))}
        </span>
    );
}

/** The IP address of a record, or a dash when none is kept. */
function Ip({ value }: { value: string | null }) {
    return value === null ? <span className='text-muted'>-</span> : <span className='font-mono text-sm'>{value}</span>;
}

/**
 * The rows of the audit log: time, actor (with the mark of a deleted
 * user), event with its details, result, target (a link to its page when
 * the viewer can open one) and IP address. Event names stay in English.
 */
export function AuditLogList({ rows, caption, inset }: LogListProps<AuditLogEntry>) {
    const { t } = useTranslation();
    const me = useMe();
    const admin = isAdmin(me);
    return (
        <DataList
            inset={inset}
            tableFrom='wide'
            caption={caption}
            rows={rows}
            rowKey={r => r.id}
            columns={[
                {
                    key: 'time',
                    header: t('logs.time'),
                    cell: r => formatLogDateTime(r.occurred_at, me.timezone),
                    className: 'whitespace-nowrap font-mono text-sm',
                },
                {
                    key: 'actor',
                    header: t('logs.actor'),
                    cell: r => (
                        <span className='wrap-anywhere'>
                            {actorText(r)}
                            {r.actor_deleted && <span className='text-muted'> {t('logs.deletedActor')}</span>}
                            {r.api_key_prefix !== null && (
                                <span className='block font-mono text-sm text-muted'>{r.api_key_prefix}</span>
                            )}
                        </span>
                    ),
                },
                {
                    key: 'event',
                    header: t('logs.event'),
                    cell: r => (
                        <>
                            <EventName name={r.action} />
                            {Object.keys(r.details).length > 0 && (
                                <details className='mt-1'>
                                    <summary className='cursor-pointer text-sm text-muted'>{t('logs.details')}</summary>
                                    <pre className='mt-1 max-w-sm overflow-x-auto rounded bg-subtle p-2 text-sm whitespace-pre-wrap break-all'>
                                        {JSON.stringify(r.details, null, 2)}
                                    </pre>
                                </details>
                            )}
                        </>
                    ),
                },
                {
                    key: 'result',
                    header: t('logs.result'),
                    cell: r => (
                        <Badge tone={r.result === 'success' ? 'success' : 'danger'}>
                            {t(`logs.results.${r.result}`)}
                        </Badge>
                    ),
                },
                {
                    key: 'target',
                    header: t('logs.target'),
                    cell: r => {
                        if (r.target_type === null) {
                            return <span className='text-muted'>-</span>;
                        }
                        const text = r.target_id === null ? r.target_type : `${r.target_type} #${r.target_id}`;
                        const path = targetPath(r.target_type, r.target_id);
                        const linked = path !== null && (admin || !path.startsWith('/admin/'));
                        return linked ? (
                            <Link to={path} className={`${TEXT_LINK} font-mono text-sm`}>
                                {text}
                            </Link>
                        ) : (
                            <span className='font-mono text-sm'>{text}</span>
                        );
                    },
                },
                { key: 'ip', header: t('logs.ip'), cell: r => <Ip value={r.ip} /> },
            ]}
        />
    );
}

/**
 * The rows of the access log: time, event, file and file request (links to
 * their pages), IP address and user agent. Event names stay in English.
 */
export function AccessLogList({ rows, caption, inset }: LogListProps<AccessLogEntry>) {
    const { t } = useTranslation();
    const me = useMe();
    return (
        <DataList
            inset={inset}
            tableFrom='wide'
            caption={caption}
            rows={rows}
            rowKey={r => r.id}
            columns={[
                {
                    key: 'time',
                    header: t('logs.time'),
                    cell: r => formatLogDateTime(r.occurred_at, me.timezone),
                    className: 'whitespace-nowrap font-mono text-sm',
                },
                {
                    key: 'event',
                    header: t('logs.event'),
                    cell: r => <EventName name={r.event} />,
                },
                {
                    key: 'file',
                    header: t('logs.file'),
                    cell: r =>
                        r.file_id === null ? (
                            <span className='text-muted'>-</span>
                        ) : (
                            <Link to={`/files/${r.file_id}`} className={`${TEXT_LINK} wrap-anywhere`}>
                                {r.file_name ?? `#${r.file_id}`}
                            </Link>
                        ),
                },
                {
                    key: 'request',
                    header: t('logs.request'),
                    cell: r =>
                        r.file_request_id === null ? (
                            <span className='text-muted'>-</span>
                        ) : (
                            <Link to={`/requests/${r.file_request_id}`} className={`${TEXT_LINK} wrap-anywhere`}>
                                {r.request_title ?? `#${r.file_request_id}`}
                            </Link>
                        ),
                },
                { key: 'ip', header: t('logs.ip'), cell: r => <Ip value={r.ip} /> },
                { key: 'ua', header: t('logs.userAgent'), cell: r => <UserAgent value={r.user_agent} /> },
            ]}
        />
    );
}
