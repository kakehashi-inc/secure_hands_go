import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { api, isApiError } from '../../api/client';
import type { FilePage, FileRequest } from '../../api/types';
import { Button } from '../../components/Button';
import { Dialog } from '../../components/Dialog';
import { RadioGroup } from '../../components/Field';
import { InlineAlert } from '../../components/InlineAlert';
import { formatBytes, formatNumber } from '../../i18n/format';
import { errorMessage } from '../../lib/errors';
import { useRequestActions, type ReceivedHandling } from './requestActions';

/** How many received files one read of the total size asks for. */
const SIZE_PAGE = 200;

/** The total size of the received files of a link: being read, read, or not readable by the user. */
type TotalSize = { kind: 'reading' } | { kind: 'read'; bytes: number } | { kind: 'unknown' };

/** Adds up the sizes of the received files of the link id, a page at a time, until signal aborts. */
async function receivedBytes(id: number, signal: AbortSignal): Promise<number> {
    let bytes = 0;
    let cursor: string | null = null;
    do {
        const page: FilePage = await api<FilePage>(`/file-requests/${id}/files`, {
            query: { limit: SIZE_PAGE, cursor },
            signal,
        });
        for (const f of page.items) {
            bytes += f.size;
        }
        cursor = page.next_cursor ?? null;
    } while (cursor !== null);
    return bytes;
}

/**
 * Asks before deleting a link. With received files it shows their number
 * and total size and makes the user choose between deleting them with the
 * link and moving them to the user, without a choice made in advance. The
 * deletion can be undone for 10 seconds; moved files stay moved.
 */
export function RequestDeleteDialog({
    request,
    onClose,
    onDeleted,
}: {
    request: FileRequest;
    onClose: () => void;
    onDeleted: () => void;
}) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const actions = useRequestActions();
    // Files may arrive after the link was read: the server then asks for the choice too.
    const [asked, setAsked] = useState(false);
    const withFiles = request.received_count > 0 || asked;
    const [handling, setHandling] = useState<ReceivedHandling | null>(null);
    const [total, setTotal] = useState<TotalSize>({ kind: 'reading' });
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState<string | null>(null);

    useEffect(() => {
        if (!withFiles) {
            return;
        }
        const ac = new AbortController();
        receivedBytes(request.id, ac.signal).then(
            bytes => setTotal({ kind: 'read', bytes }),
            () => {
                if (!ac.signal.aborted) {
                    setTotal({ kind: 'unknown' });
                }
            }
        );
        return () => ac.abort();
    }, [request.id, withFiles]);

    const confirm = async () => {
        if (withFiles && handling === null) {
            setError(t('requests.delete.choose'));
            return;
        }
        setBusy(true);
        setError(null);
        try {
            await actions.remove(request, withFiles ? handling : null);
            onDeleted();
        } catch (e) {
            if (
                isApiError(e, 'validation_failed') &&
                (e.params.errors ?? []).some(x => x.field === 'received' && x.rule === 'required')
            ) {
                setAsked(true);
                setError(t('requests.delete.arrived'));
            } else {
                setError(errorMessage(t, e));
            }
        } finally {
            setBusy(false);
        }
    };

    const count = Math.max(request.received_count, 0);
    const size =
        total.kind === 'read'
            ? formatBytes(total.bytes, lang)
            : total.kind === 'reading'
              ? t('requests.delete.sizeReading')
              : t('requests.delete.sizeUnknown');

    return (
        <>
            <Dialog
                open
                title={t('requests.delete.title', { title: request.title })}
                onClose={onClose}
                footer={
                    <>
                        <Button onClick={onClose}>{t('common.cancel')}</Button>
                        <Button
                            variant='danger'
                            icon='delete'
                            busy={busy}
                            disabled={withFiles && handling === null}
                            onClick={() => void confirm()}
                        >
                            {t('common.delete')}
                        </Button>
                    </>
                }
            >
                <p className='text-sm'>{t('requests.delete.body')}</p>
                {withFiles && (
                    <>
                        <p className='rounded-md bg-subtle px-3 py-2 text-sm' aria-live='polite'>
                            {count > 0
                                ? t('requests.delete.summary', { count, value: formatNumber(count, lang), size })
                                : t('requests.delete.summaryUnknown', { size })}
                        </p>
                        <RadioGroup<ReceivedHandling>
                            legend={t('requests.delete.handling')}
                            name='received-handling'
                            value={handling ?? ('' as ReceivedHandling)}
                            onChange={setHandling}
                            options={[
                                {
                                    value: 'delete',
                                    label: t('requests.delete.withFiles'),
                                    description: t('requests.delete.withFilesHelp'),
                                },
                                {
                                    value: 'move',
                                    label: t('requests.delete.moveToMe'),
                                    description: t('requests.delete.moveToMeHelp'),
                                },
                            ]}
                        />
                    </>
                )}
                {error !== null && (
                    <InlineAlert tone='danger' live>
                        {error}
                    </InlineAlert>
                )}
            </Dialog>
            {actions.lossDialog}
        </>
    );
}
