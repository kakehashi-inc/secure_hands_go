import { useState } from 'react';
import type { TFunction } from 'i18next';
import { useTranslation } from 'react-i18next';
import { api } from '../../api/client';
import { invalidate } from '../../api/query';
import { Button } from '../../components/Button';
import { Dialog } from '../../components/Dialog';
import { useE2ELossConfirm } from '../../components/E2ELossConfirm';
import { useUnlockPrompt } from '../../components/E2EUnlockDialog';
import { EMAIL_INPUT } from '../../components/Field';
import { InlineAlert } from '../../components/InlineAlert';
import { GroupSelect } from '../../components/OwnerRow';
import { RadioRow, type RadioChoice } from '../../components/RadioRow';
import { INPUT_INLINE } from '../../components/styles';
import { useToast } from '../../components/Toast';
import { useUnlocked } from '../../e2e/keyState';
import { useOpenedFile, type OpenableFile } from '../../e2e/openedFile';
import { ownerEnvelope } from '../../e2e/ownerEnvelope';
import { errorMessage } from '../../lib/errors';
import { transferTargets, type RightsFile } from '../../lib/fileRights';
import { useMe } from '../../session/session';
import { useGroupOptions } from './UploadPanel';

type TransferTarget = 'me' | 'group' | 'user';

/**
 * Changes the owner of a file, or of the file request link whose transfer
 * path is given, to one of the owners the user may give it: the user, a
 * group, or (admins) another user by email address. An end-to-end file
 * whose key the user opens gets its owner envelope made again for the
 * user or for the current generation of the key of the group; otherwise
 * the dialog says who can still show its link. When the server answers
 * that end-to-end files would no longer open, it asks before going on.
 */
export function TransferDialog({
    file,
    path = `/files/${file.id}/transfer`,
    e2e,
    mineLabel,
    note,
    onClose,
    onDone,
}: {
    file: RightsFile & { id: number };
    /** The API path of the transfer. */
    path?: string;
    /** The file, when it is an end-to-end file. */
    e2e?: OpenableFile;
    /** How the user as the new owner is called (the files of the user by default). */
    mineLabel?: string;
    /** What else the change does. */
    note?: string;
    onClose: () => void;
    onDone: () => void;
}) {
    const { t } = useTranslation();
    const me = useMe();
    const toast = useToast();
    const loss = useE2ELossConfirm();
    const unlock = useUnlockPrompt();
    const unlocked = useUnlocked();
    const opened = useOpenedFile(e2e ?? null);
    const { groups } = useGroupOptions(me);
    const allowed = transferTargets(me, file, groups);
    const targetGroups = allowed.groups;
    const [target, setTarget] = useState<TransferTarget>(
        allowed.me ? 'me' : targetGroups.length > 0 ? 'group' : 'user'
    );
    const [groupId, setGroupId] = useState(targetGroups[0]?.id ?? 0);
    const [email, setEmail] = useState('');
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState<unknown>(null);

    const choices: RadioChoice<TransferTarget>[] = [];
    if (allowed.me) {
        choices.push({ value: 'me', label: mineLabel ?? t('limits.ownerMine') });
    }
    if (targetGroups.length > 0) {
        choices.push({
            value: 'group',
            label: t('limits.ownerGroup'),
            control: labelId => (
                <GroupSelect
                    labelledBy={labelId}
                    groups={targetGroups}
                    value={groupId}
                    onChange={id => {
                        setGroupId(id);
                        setTarget('group');
                    }}
                />
            ),
        });
    }
    if (allowed.user) {
        choices.push({
            value: 'user',
            label: t('transfer.toUser'),
            control: () => (
                <input
                    {...EMAIL_INPUT}
                    className={`${INPUT_INLINE} w-64`}
                    aria-label={t('transfer.email')}
                    placeholder={t('security.email')}
                    value={email}
                    onChange={e => {
                        setEmail(e.currentTarget.value);
                        setTarget('user');
                    }}
                />
            ),
        });
    }

    const submit = async () => {
        setBusy(true);
        setError(null);
        try {
            const toGroup = groupId || targetGroups[0]?.id;
            const body =
                target === 'me'
                    ? { owner_user_id: me.id }
                    : target === 'group'
                      ? { owner_group_id: toGroup }
                      : { owner_email: email.trim() };
            const rewrap =
                opened.status !== 'open' || target === 'user' || toGroup === undefined
                    ? null
                    : await ownerEnvelope(
                          opened.key,
                          target === 'me'
                              ? { kind: 'user' }
                              : { kind: 'group', groupId: toGroup, member: me.groups.some(g => g.id === toGroup) },
                          false
                      );
            const sent = rewrap === null ? body : { ...body, e2e_rewrap: rewrap };
            const done = await loss.run(accept =>
                api(path, { method: 'POST', body: accept ? { ...sent, accept_e2e_loss: true } : sent })
            );
            if (!done) {
                return;
            }
            invalidate('files');
            invalidate('requests');
            invalidate('me');
            toast.success(t('transfer.done'));
            onDone();
        } catch (e) {
            setError(e);
        } finally {
            setBusy(false);
        }
    };

    return (
        <>
            <Dialog
                open
                size='lg'
                title={t('transfer.title')}
                onClose={onClose}
                onSubmit={e => {
                    e.preventDefault();
                    void submit();
                }}
                footer={
                    <>
                        <Button onClick={onClose}>{t('common.cancel')}</Button>
                        <Button
                            variant='primary'
                            type='submit'
                            busy={busy}
                            disabled={choices.length === 0 || (target === 'user' && email.trim() === '')}
                        >
                            {t('transfer.submit')}
                        </Button>
                    </>
                }
            >
                {choices.length === 0 ? (
                    <p className='text-muted'>{t('transfer.nothing')}</p>
                ) : (
                    <>
                        <RadioRow<TransferTarget>
                            label={t('transfer.target')}
                            value={target}
                            options={choices}
                            onChange={setTarget}
                        />
                        <p className='text-sm text-muted'>
                            {note} {t('transfer.note')}
                        </p>
                        {e2e !== undefined &&
                            (opened.status !== 'open' ||
                                target === 'user' ||
                                (target === 'me' && unlocked === null)) && (
                                <InlineAlert tone='info'>
                                    {t('transfer.e2eKeep', { who: e2eHolders(t, file) })}
                                    {opened.status === 'problem' && opened.problem === 'locked' && (
                                        <Button
                                            size='sm'
                                            icon='lock_open'
                                            className='mt-2'
                                            onClick={() => void unlock.ask()}
                                        >
                                            {t('e2e.file.unlock')}
                                        </Button>
                                    )}
                                </InlineAlert>
                            )}
                    </>
                )}
                {error !== null && (
                    <InlineAlert tone='danger' live>
                        {errorMessage(t, error)}
                    </InlineAlert>
                )}
            </Dialog>
            {loss.dialog}
            {unlock.dialog}
        </>
    );
}

/** Returns who can open the owner envelope of an end-to-end file: the members of its group, or its owner or uploader. */
function e2eHolders(t: TFunction, file: RightsFile): string {
    if (file.owner_group !== null) {
        return t('transfer.e2eGroupMembers', { name: file.owner_group.name });
    }
    return file.owner_user?.display_name ?? t('transfer.e2eUploader');
}
