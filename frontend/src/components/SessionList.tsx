import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import type { Session } from '../api/types';
import { formatListDateTime, formatRelative } from '../i18n/format';
import { describeUserAgent } from '../lib/userAgent';
import { useMe } from '../session/session';
import { Badge } from './Badge';
import { DataList } from './DataList';

/** The browser and OS of a session, or the start of its User-Agent. */
function Device({ session }: { session: Session }) {
    const { t } = useTranslation();
    const d = describeUserAgent(session.user_agent);
    const name =
        d.browser !== null && d.os !== null
            ? t('sessions.device', { browser: d.browser, os: d.os })
            : (d.browser ?? d.os ?? d.raw ?? t('sessions.unknownDevice'));
    return (
        <span className='inline-flex flex-wrap items-center gap-2'>
            <span>{name}</span>
            {session.current && <Badge tone='accent'>{t('sessions.current')}</Badge>}
        </span>
    );
}

/** The browser sessions of a user; actions gives the buttons of a row. */
export function SessionList({
    sessions,
    actions,
}: {
    sessions: readonly Session[];
    actions?: (session: Session) => ReactNode;
}) {
    const { t, i18n } = useTranslation();
    const me = useMe();
    return (
        <DataList
            inset
            caption={t('sessions.caption')}
            rows={sessions}
            rowKey={s => s.id}
            columns={[
                { key: 'device', header: t('sessions.deviceColumn'), cell: s => <Device session={s} /> },
                { key: 'ip', header: t('sessions.ip'), cell: s => s.ip ?? t('common.none') },
                {
                    key: 'seen',
                    header: t('sessions.lastSeen'),
                    cell: s => formatRelative(s.last_seen_at, i18n.language, me.timezone),
                },
                {
                    key: 'created',
                    header: t('sessions.created'),
                    cell: s => formatListDateTime(s.created_at, me.timezone),
                },
                {
                    key: 'expires',
                    header: t('sessions.expires'),
                    cell: s => formatListDateTime(s.expires_at, me.timezone),
                },
            ]}
            actions={actions}
            actionsHeader={<span className='sr-only'>{t('common.actions')}</span>}
        />
    );
}
