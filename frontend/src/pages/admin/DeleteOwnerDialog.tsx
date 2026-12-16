import { useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { api, isApiError, type Query } from '../../api/client';
import type { GroupLookup } from '../../api/types';
import { Button } from '../../components/Button';
import { Dialog } from '../../components/Dialog';
import { EMAIL_INPUT, RadioGroup, TextField } from '../../components/Field';
import { InlineAlert } from '../../components/InlineAlert';
import { errorMessage } from '../../lib/errors';

/** What happens to the files and links that the deleted user or group owns. */
type Handling = 'delete' | 'move_to_shared' | 'transfer';

/** What happens to the received files of the deleted links: deleted with them, or moved to the executor. */
type ReceivedHandling = 'delete' | 'move';

export interface DeleteOwnerDialogProps {
    open: boolean;
    title: string;
    /** The text to type before the owned things are deleted (the email address or the group name). */
    confirmText: string;
    confirmLabel: string;
    /** The query name of the handling: files for users, items for groups. */
    handlingParam: 'files' | 'items';
    /** The warning above the choices. */
    children: ReactNode;
    /** Deletes with the query of the choices. */
    onDelete: (query: Query) => Promise<void>;
    onClose: () => void;
}

/**
 * Deletes a user or a group after the choice of what happens to what it
 * owns: deleted, moved to shared, or moved to a user or a group. Deleting
 * needs the confirmation text typed, and the choice for the received files
 * of its file request links (deleted with them or moved to the executor),
 * which has no choice made in advance and is sent only when made.
 */
export function DeleteOwnerDialog({
    open,
    title,
    confirmText,
    confirmLabel,
    handlingParam,
    children,
    onDelete,
    onClose,
}: DeleteOwnerDialogProps) {
    const { t } = useTranslation();
    const [handling, setHandling] = useState<Handling>('delete');
    const [received, setReceived] = useState<ReceivedHandling | null>(null);
    const [receivedError, setReceivedError] = useState<string | null>(null);
    const [target, setTarget] = useState<'user' | 'group'>('user');
    const [targetValue, setTargetValue] = useState('');
    const [typed, setTyped] = useState('');
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState<string | null>(null);
    const [targetError, setTargetError] = useState<string | null>(null);

    const close = () => {
        setHandling('delete');
        setReceived(null);
        setReceivedError(null);
        setTarget('user');
        setTargetValue('');
        setTyped('');
        setError(null);
        setTargetError(null);
        onClose();
    };

    const ready = handling !== 'delete' || typed.trim() === confirmText;

    const run = async () => {
        setError(null);
        setTargetError(null);
        setReceivedError(null);
        const query: Query = { [handlingParam]: handling };
        if (handling === 'delete' && received !== null) {
            query.received = received;
        }
        if (handling === 'transfer') {
            const value = targetValue.trim();
            if (value === '') {
                setTargetError(t('validation.required'));
                return;
            }
            setBusy(true);
            try {
                if (target === 'user') {
                    query.to_user_email = value;
                } else {
                    query.to_group_id = (await api<GroupLookup>('/groups/lookup', { query: { name: value } })).id;
                }
            } catch (e) {
                setBusy(false);
                setTargetError(errorMessage(t, e));
                return;
            }
        }
        setBusy(true);
        try {
            await onDelete(query);
            close();
        } catch (e) {
            if (
                isApiError(e, 'validation_failed') &&
                (e.params.errors ?? []).some(x => x.field === 'received' && x.rule === 'required')
            ) {
                setReceivedError(t('admin.receivedRequired'));
            } else {
                setError(errorMessage(t, e));
            }
        } finally {
            setBusy(false);
        }
    };

    return (
        <Dialog
            open={open}
            title={title}
            onClose={close}
            wide
            footer={
                <>
                    <Button onClick={close}>{t('common.cancel')}</Button>
                    <Button variant='danger' busy={busy} disabled={!ready} onClick={() => void run()}>
                        {confirmLabel}
                    </Button>
                </>
            }
        >
            <InlineAlert tone='warning'>{children}</InlineAlert>
            <RadioGroup<Handling>
                legend={t('admin.handling')}
                name='handling'
                value={handling}
                onChange={setHandling}
                options={[
                    { value: 'delete', label: t('admin.handlingDelete') },
                    { value: 'move_to_shared', label: t('admin.handlingShared') },
                    { value: 'transfer', label: t('admin.handlingTransfer') },
                ]}
            />
            {handling === 'transfer' && (
                <div className='space-y-3 border-l-2 border-line pl-4'>
                    <RadioGroup<'user' | 'group'>
                        legend={t('admin.transferTo')}
                        name='target'
                        inline
                        value={target}
                        onChange={v => {
                            setTarget(v);
                            setTargetValue('');
                        }}
                        options={[
                            { value: 'user', label: t('admin.transferUser') },
                            { value: 'group', label: t('admin.transferGroup') },
                        ]}
                    />
                    {target === 'user' ? (
                        <TextField
                            label={t('admin.transferUserEmail')}
                            {...EMAIL_INPUT}
                            autoComplete='email'
                            value={targetValue}
                            onChange={e => setTargetValue(e.currentTarget.value)}
                            error={targetError}
                        />
                    ) : (
                        <TextField
                            label={t('admin.transferGroupName')}
                            value={targetValue}
                            onChange={e => setTargetValue(e.currentTarget.value)}
                            error={targetError}
                            autoComplete='off'
                        />
                    )}
                </div>
            )}
            {handling === 'move_to_shared' && <p className='text-xs text-muted'>{t('admin.receivedToExecutor')}</p>}
            {handling === 'delete' && (
                <div className='space-y-1 border-l-2 border-line pl-4'>
                    <RadioGroup<ReceivedHandling>
                        legend={t('admin.received')}
                        name='received'
                        value={received ?? ('' as ReceivedHandling)}
                        onChange={setReceived}
                        options={[
                            { value: 'delete', label: t('admin.receivedDelete') },
                            { value: 'move', label: t('admin.receivedMove') },
                        ]}
                    />
                    <p className='text-xs text-muted'>{t('admin.receivedHelp')}</p>
                    {receivedError !== null && (
                        <p className='text-xs font-medium text-danger' role='alert'>
                            {receivedError}
                        </p>
                    )}
                </div>
            )}
            {handling === 'delete' && (
                <TextField
                    label={t('admin.typeToConfirm', { text: confirmText })}
                    value={typed}
                    onChange={e => setTyped(e.currentTarget.value)}
                    autoComplete='off'
                    spellCheck={false}
                />
            )}
            {error !== null && (
                <InlineAlert tone='danger' live>
                    {error}
                </InlineAlert>
            )}
        </Dialog>
    );
}
