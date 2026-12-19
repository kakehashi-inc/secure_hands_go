import { useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { api, isApiError, type Query } from '../../api/client';
import type { GroupLookup } from '../../api/types';
import { Button } from '../../components/Button';
import { Dialog } from '../../components/Dialog';
import { EMAIL_INPUT, TextField } from '../../components/Field';
import { InlineAlert } from '../../components/InlineAlert';
import { RadioRow } from '../../components/RadioRow';
import { INPUT_INLINE } from '../../components/styles';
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

/** Who receives the owned things: a user by the email address, or a group by its name. */
function TransferTarget({
    kind,
    value,
    errorId,
    onKind,
    onValue,
}: {
    kind: 'user' | 'group';
    value: string;
    errorId: string | undefined;
    onKind: (kind: 'user' | 'group') => void;
    onValue: (value: string) => void;
}) {
    const { t } = useTranslation();
    return (
        <div className='flex flex-wrap gap-2'>
            <select
                className={INPUT_INLINE}
                aria-label={t('admin.transferTo')}
                value={kind}
                onChange={e => onKind(e.currentTarget.value as 'user' | 'group')}
            >
                <option value='user'>{t('admin.transferUser')}</option>
                <option value='group'>{t('admin.transferGroup')}</option>
            </select>
            <input
                {...(kind === 'user' ? { ...EMAIL_INPUT, autoComplete: 'email' } : { autoComplete: 'off' })}
                className={`${INPUT_INLINE} w-72`}
                aria-label={kind === 'user' ? t('admin.transferUserEmail') : t('admin.transferGroupName')}
                placeholder={kind === 'user' ? t('security.email') : t('groups.name')}
                aria-invalid={errorId !== undefined || undefined}
                aria-describedby={errorId}
                value={value}
                onChange={e => onValue(e.currentTarget.value)}
            />
        </div>
    );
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
            size='lg'
            footer={
                <>
                    <Button onClick={close}>{t('common.cancel')}</Button>
                    <Button variant='danger-solid' busy={busy} disabled={!ready} onClick={() => void run()}>
                        {confirmLabel}
                    </Button>
                </>
            }
        >
            <InlineAlert tone='warning'>{children}</InlineAlert>
            <div data-rows className='space-y-4'>
                <RadioRow<Handling>
                    label={t('admin.handling')}
                    value={handling}
                    onChange={setHandling}
                    stacked
                    error={targetError}
                    options={[
                        { value: 'delete', label: t('admin.handlingDelete') },
                        {
                            value: 'move_to_shared',
                            label: t('admin.handlingShared'),
                            note: t('admin.receivedToExecutor'),
                        },
                        {
                            value: 'transfer',
                            label: t('admin.handlingTransfer'),
                            control: (_, errorId) => (
                                <TransferTarget
                                    kind={target}
                                    value={targetValue}
                                    errorId={errorId}
                                    onKind={v => {
                                        setTarget(v);
                                        setTargetValue('');
                                    }}
                                    onValue={setTargetValue}
                                />
                            ),
                        },
                    ]}
                />
                {handling === 'delete' && (
                    <>
                        <RadioRow<ReceivedHandling>
                            label={t('admin.received')}
                            value={received ?? ('' as ReceivedHandling)}
                            onChange={setReceived}
                            error={receivedError}
                            options={[
                                { value: 'delete', label: t('admin.receivedDelete') },
                                { value: 'move', label: t('admin.receivedMove'), note: t('admin.receivedHelp') },
                            ]}
                        />
                        <TextField
                            label={t('admin.typeToConfirm', { text: confirmText })}
                            value={typed}
                            onChange={e => setTyped(e.currentTarget.value)}
                            autoComplete='off'
                            spellCheck={false}
                        />
                    </>
                )}
            </div>
            {error !== null && (
                <InlineAlert tone='danger' live>
                    {error}
                </InlineAlert>
            )}
        </Dialog>
    );
}
