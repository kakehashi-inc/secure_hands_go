import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { api } from '../../../api/client';
import type { LogPurgeResult } from '../../../api/types';
import { Button } from '../../../components/Button';
import { DateTimeField } from '../../../components/DateTimeField';
import { Dialog } from '../../../components/Dialog';
import { FormRows } from '../../../components/FormRows';
import { InlineAlert } from '../../../components/InlineAlert';
import { RadioRow } from '../../../components/RadioRow';
import { useToast } from '../../../components/Toast';
import { useNow } from '../../../hooks/useNow';
import { formatLogDateTime, formatNumber, utcToZonedTime } from '../../../i18n/format';
import { EMPTY_DATE_TIME, readDateTime, type DateTimeValue } from '../../../lib/dateTimeInput';
import { errorMessage } from '../../../lib/errors';
import { daysBefore, latestPurgeBefore, type LogKind } from '../../../lib/logQuery';
import { useMe } from '../../../session/session';

/** The choices of "older than", in days. */
const AGES = ['30', '90', '180', '365'] as const;

type Age = (typeof AGES)[number] | 'custom';

/**
 * The deletion of old log records (DELETE /logs/<kind>?before=), for
 * administrators: the log, and records older than 30, 90, 180 or 365 days
 * or than a chosen time that is at least 30 days ago. Records at the
 * chosen time itself stay. It asks to confirm with the time before it
 * deletes.
 */
export function LogPurgeDialog({
    open,
    kind,
    onClose,
    onDone,
}: {
    open: boolean;
    kind: LogKind;
    onClose: () => void;
    onDone: () => void;
}) {
    const { t, i18n } = useTranslation();
    const me = useMe();
    const toast = useToast();
    const now = useNow();
    const [target, setTarget] = useState<LogKind>(kind);
    const [age, setAge] = useState<Age>('90');
    const [custom, setCustom] = useState<DateTimeValue>(EMPTY_DATE_TIME);
    const [confirming, setConfirming] = useState<Date | null>(null);
    const [error, setError] = useState<string | null>(null);
    const [busy, setBusy] = useState(false);
    const latest = latestPurgeBefore(now);
    const wall = utcToZonedTime(latest, me.timezone);

    const close = () => {
        setConfirming(null);
        setError(null);
        onClose();
    };

    const choose = () => {
        setError(null);
        if (age !== 'custom') {
            setConfirming(daysBefore(Date.now(), Number(age)));
            return;
        }
        const at = readDateTime(custom, me.timezone);
        if (typeof at === 'string') {
            setError(at === 'empty' ? t('validation.required') : t('logs.filter.timeInvalid'));
            return;
        }
        if (at.getTime() > latestPurgeBefore(Date.now()).getTime()) {
            setError(t('logs.purge.tooRecent'));
            return;
        }
        setConfirming(at);
    };

    const purge = async () => {
        if (confirming === null) {
            return;
        }
        setBusy(true);
        setError(null);
        try {
            const before = confirming.toISOString().replace(/\.\d{3}Z$/, 'Z');
            const res = await api<LogPurgeResult>(`/logs/${target}`, { method: 'DELETE', query: { before } });
            toast.success(t('logs.purge.done', { count: formatNumber(res.deleted, i18n.language) }));
            onDone();
            close();
        } catch (err) {
            setError(errorMessage(t, err));
        } finally {
            setBusy(false);
        }
    };

    return (
        <Dialog
            open={open}
            title={t('logs.purge.title')}
            onClose={close}
            size='lg'
            footer={
                confirming === null ? (
                    <>
                        <Button onClick={close}>{t('common.cancel')}</Button>
                        <Button variant='primary' onClick={choose}>
                            {t('logs.purge.next')}
                        </Button>
                    </>
                ) : (
                    <>
                        <Button
                            onClick={() => {
                                setConfirming(null);
                                setError(null);
                            }}
                        >
                            {t('logs.purge.back')}
                        </Button>
                        <Button variant='danger-solid' busy={busy} onClick={() => void purge()}>
                            {t('logs.purge.submit')}
                        </Button>
                    </>
                )
            }
        >
            {confirming === null ? (
                <>
                    <p className='text-sm text-muted'>{t('logs.purge.help')}</p>
                    <FormRows>
                        <RadioRow<LogKind>
                            label={t('logs.purge.kind')}
                            value={target}
                            onChange={setTarget}
                            options={[
                                { value: 'audit', label: t('logs.kinds.audit') },
                                { value: 'access', label: t('logs.kinds.access') },
                            ]}
                        />
                        <RadioRow<Age>
                            label={t('logs.purge.olderThan')}
                            value={age}
                            onChange={setAge}
                            error={error}
                            options={[
                                ...AGES.map(d => ({ value: d, label: t('logs.purge.days', { days: d }) })),
                                {
                                    value: 'custom',
                                    label: t('logs.purge.custom'),
                                    control: (_, errorId) => (
                                        <DateTimeField
                                            legend={t('logs.purge.before')}
                                            hideLegend
                                            value={custom}
                                            onChange={setCustom}
                                            timeZone={me.timezone}
                                            describedBy={errorId}
                                            max={{ year: wall.year, month: wall.month, day: wall.day }}
                                        />
                                    ),
                                },
                            ]}
                        />
                    </FormRows>
                </>
            ) : (
                <InlineAlert tone='warning'>
                    {t('logs.purge.confirm', {
                        kind: t(`logs.kinds.${target}`),
                        time: formatLogDateTime(confirming, me.timezone),
                    })}
                </InlineAlert>
            )}
            {confirming !== null && error !== null && (
                <InlineAlert tone='danger' live>
                    {error}
                </InlineAlert>
            )}
        </Dialog>
    );
}
