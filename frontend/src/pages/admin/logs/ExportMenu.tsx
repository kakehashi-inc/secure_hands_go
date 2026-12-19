import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { InlineAlert } from '../../../components/InlineAlert';
import { Menu } from '../../../components/Menu';
import { logApiQuery, type LogFilter, type LogKind } from '../../../lib/logQuery';
import { useMe } from '../../../session/session';
import { downloadLogExport, exportErrorMessage } from './logExport';

/** The menu that exports the rows that the filter selects as CSV or JSON, with its error. */
export function ExportMenu({ kind, filter }: { kind: LogKind; filter: LogFilter }) {
    const { t } = useTranslation();
    const me = useMe();
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState<string | null>(null);
    const run = async (format: 'csv' | 'json') => {
        setBusy(true);
        setError(null);
        try {
            await downloadLogExport(kind, format, logApiQuery(kind, filter), me.timezone);
        } catch (err) {
            setError(exportErrorMessage(t, err));
        } finally {
            setBusy(false);
        }
    };
    return (
        <div className='space-y-2'>
            <div className='flex justify-end' aria-busy={busy || undefined}>
                <Menu
                    showLabel
                    label={t('logs.export')}
                    disabled={busy}
                    items={[
                        { label: t('logs.exportCsv'), icon: 'download', onSelect: () => void run('csv') },
                        { label: t('logs.exportJson'), icon: 'download', onSelect: () => void run('json') },
                    ]}
                />
            </div>
            {error !== null && (
                <InlineAlert tone='danger' live>
                    {error}
                </InlineAlert>
            )}
        </div>
    );
}
