import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { api } from '../../api/client';
import { invalidate, useQuery } from '../../api/query';
import type { SavedFilter, SavedFilterList } from '../../api/types';
import { Button } from '../../components/Button';
import { ConfirmDialog } from '../../components/ConfirmDialog';
import { Dialog } from '../../components/Dialog';
import { TextField } from '../../components/Field';
import { InlineAlert } from '../../components/InlineAlert';
import { LoadError, Skeleton } from '../../components/Loading';
import { TEXT_LINK } from '../../components/styles';
import { useToast } from '../../components/Toast';
import { errorMessage, fieldErrors } from '../../lib/errors';

/** Saved conditions per user. */
const MAX_SAVED_FILTERS = 50;
const MAX_NAME = 100;

/** Asks for the name of a saved condition and saves it (a new one, or the new name of one). */
function NameDialog({
    open,
    title,
    initial,
    onSave,
    onClose,
}: {
    open: boolean;
    title: string;
    initial: string;
    onSave: (name: string) => Promise<void>;
    onClose: () => void;
}) {
    const { t } = useTranslation();
    const [name, setName] = useState(initial);
    const [error, setError] = useState<string | null>(null);
    const [busy, setBusy] = useState(false);
    const submit = async () => {
        if (name.trim() === '') {
            setError(t('savedFilters.nameRequired'));
            return;
        }
        setBusy(true);
        try {
            await onSave(name.trim());
            onClose();
        } catch (e) {
            setError(fieldErrors(t, e).name ?? errorMessage(t, e));
        } finally {
            setBusy(false);
        }
    };
    return (
        <Dialog
            open={open}
            title={title}
            onClose={onClose}
            onSubmit={e => {
                e.preventDefault();
                void submit();
            }}
            footer={
                <>
                    <Button onClick={onClose}>{t('common.cancel')}</Button>
                    <Button variant='primary' type='submit' busy={busy}>
                        {t('common.save')}
                    </Button>
                </>
            }
        >
            <TextField
                label={t('savedFilters.name')}
                value={name}
                maxLength={MAX_NAME * 2}
                onChange={e => setName(e.currentTarget.value)}
                error={error}
                autoFocus
            />
        </Dialog>
    );
}

/**
 * The saved conditions of the user: applying one, saving the conditions
 * of the list, renaming and deleting.
 */
export function SavedFiltersDialog({
    open,
    query,
    onApply,
    onClose,
}: {
    open: boolean;
    /** The normalized query of the conditions of the list. */
    query: string;
    onApply: (query: string) => void;
    onClose: () => void;
}) {
    const { t } = useTranslation();
    const toast = useToast();
    const { data, error, refetch } = useQuery<SavedFilterList>(open ? 'me/saved-filters' : null, () =>
        api<SavedFilterList>('/me/saved-filters')
    );
    const [naming, setNaming] = useState<{ filter: SavedFilter | null } | null>(null);
    const [deleting, setDeleting] = useState<SavedFilter | null>(null);
    const items = data?.items ?? [];
    const full = items.length >= MAX_SAVED_FILTERS;

    const save = async (name: string) => {
        if (naming?.filter) {
            await api(`/me/saved-filters/${naming.filter.id}`, {
                method: 'PATCH',
                body: { name },
                ifMatch: naming.filter.etag,
            });
            toast.success(t('savedFilters.renamed'));
        } else {
            await api('/me/saved-filters', { method: 'POST', body: { name, query } });
            toast.success(t('savedFilters.saved'));
        }
        invalidate('me/saved-filters');
    };

    return (
        <>
            <Dialog
                open={open && naming === null && deleting === null}
                title={t('savedFilters.title')}
                onClose={onClose}
            >
                <div className='flex flex-wrap items-center justify-between gap-2'>
                    <p className='text-sm text-muted'>{t('savedFilters.description', { count: MAX_SAVED_FILTERS })}</p>
                    <Button
                        variant='primary'
                        icon='bookmark_add'
                        disabled={full || query === ''}
                        onClick={() => setNaming({ filter: null })}
                    >
                        {t('savedFilters.saveCurrent')}
                    </Button>
                </div>
                {query === '' && <p className='text-xs text-muted'>{t('savedFilters.nothingToSave')}</p>}
                {full && (
                    <InlineAlert tone='warning'>{t('savedFilters.full', { count: MAX_SAVED_FILTERS })}</InlineAlert>
                )}
                {error !== undefined && data === undefined && <LoadError error={error} retry={refetch} />}
                {data === undefined && error === undefined && <Skeleton lines={2} />}
                {data !== undefined && items.length === 0 && (
                    <p className='text-sm text-muted'>{t('savedFilters.empty')}</p>
                )}
                {items.length > 0 && (
                    <ul className='divide-y divide-line rounded-lg border border-line'>
                        {items.map(f => (
                            <li key={f.id} className='flex flex-wrap items-center gap-2 px-3 py-2'>
                                <button
                                    type='button'
                                    className={`${TEXT_LINK} min-w-0 flex-1 text-left text-sm break-words`}
                                    onClick={() => onApply(f.query)}
                                >
                                    {f.name}
                                </button>
                                <Button size='sm' variant='ghost' onClick={() => setNaming({ filter: f })}>
                                    {t('savedFilters.rename')}
                                </Button>
                                <Button size='sm' variant='ghost' onClick={() => setDeleting(f)}>
                                    {t('common.delete')}
                                </Button>
                            </li>
                        ))}
                    </ul>
                )}
                <p className='text-xs text-muted'>{t('savedFilters.shareNote')}</p>
            </Dialog>
            {naming !== null && (
                <NameDialog
                    open
                    title={naming.filter ? t('savedFilters.rename') : t('savedFilters.saveCurrent')}
                    initial={naming.filter?.name ?? ''}
                    onSave={save}
                    onClose={() => setNaming(null)}
                />
            )}
            <ConfirmDialog
                open={deleting !== null}
                title={t('savedFilters.deleteTitle')}
                confirmLabel={t('common.delete')}
                danger
                onClose={() => setDeleting(null)}
                onConfirm={async () => {
                    if (deleting !== null) {
                        await api(`/me/saved-filters/${deleting.id}`, { method: 'DELETE' });
                        invalidate('me/saved-filters');
                    }
                }}
            >
                {t('savedFilters.deleteBody', { name: deleting?.name ?? '' })}
            </ConfirmDialog>
        </>
    );
}
