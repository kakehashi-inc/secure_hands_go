import type { TFunction } from 'i18next';
import { ApiError, apiPath, apiURL, isApiError, readError, type Query } from '../../../api/client';
import { formatFileStamp } from '../../../i18n/format';
import { saveBlob } from '../../../lib/download';
import { errorMessage } from '../../../lib/errors';
import { MAX_EXPORT_ROWS, dispositionFileName, exportFileName, type LogKind } from '../../../lib/logQuery';

/**
 * Downloads the rows of the log kind that query selects as a CSV or JSON
 * file (GET /logs/<kind>/export), named as the server names it. The file
 * is read whole before it is saved, so a refused export (such as more
 * than 100,000 rows) throws its ApiError instead of saving an error.
 */
export async function downloadLogExport(
    kind: LogKind,
    format: 'csv' | 'json',
    query: Query,
    timeZone: string,
    signal?: AbortSignal
): Promise<void> {
    let res: Response;
    try {
        res = await fetch(apiURL(apiPath(`/logs/${kind}/export`, { ...query, format })), {
            credentials: 'same-origin',
            cache: 'no-store',
            signal,
        });
    } catch (e) {
        if (e instanceof DOMException && e.name === 'AbortError') {
            throw e;
        }
        throw new ApiError(0, 'network');
    }
    if (!res.ok) {
        throw await readError(res);
    }
    const blob = await res.blob();
    const name =
        dispositionFileName(res.headers.get('Content-Disposition')) ??
        exportFileName(kind, format, formatFileStamp(Date.now(), timeZone));
    saveBlob(blob, name);
}

/** Returns the message of a failed export: too many rows, or the error of the API. */
export function exportErrorMessage(t: TFunction, err: unknown): string {
    if (
        isApiError(err, 'validation_failed') &&
        (err.params.errors ?? []).some(e => e.rule === 'out_of_range' && e.limit === MAX_EXPORT_ROWS)
    ) {
        return t('logs.exportTooMany');
    }
    return errorMessage(t, err);
}
