import { useState, type ReactNode } from 'react';
import type { TFunction } from 'i18next';
import { useTranslation } from 'react-i18next';
import type { UserE2EKey } from '../api/types';
import { E2EError } from '../crypto/envelope';
import { PASSPHRASE_MAX, PASSPHRASE_MIN } from '../crypto/userKey';
import type { UnlockedKey } from '../e2e/keyState';
import { distributePendingShares } from '../e2e/pendingShares';
import { changePassphrase, fetchMyKey, unlockMyKey, type UnlockMethod } from '../e2e/userKeys';
import { e2eErrorMessage } from '../lib/errors';
import { Button } from './Button';
import { Dialog } from './Dialog';
import { TextField } from './Field';
import { InlineAlert } from './InlineAlert';
import { TEXT_LINK } from './styles';
import { useToast } from './Toast';

/** Returns the message of a failed unlock: a wrong secret is named by the method. */
function unlockErrorText(t: TFunction, method: UnlockMethod, e: unknown): string {
    if (e instanceof E2EError && e.kind === 'open_failed') {
        return method === 'passphrase' ? t('e2e.unlock.wrongPassphrase') : t('e2e.unlock.wrongRecoveryKey');
    }
    return e2eErrorMessage(t, e);
}

/** The fields of a new passphrase and its confirmation, with the advice under them. */
export function NewPassphraseFields({
    value,
    confirm,
    onValue,
    onConfirm,
    error,
}: {
    value: string;
    confirm: string;
    onValue: (v: string) => void;
    onConfirm: (v: string) => void;
    error: string | null;
}) {
    const { t } = useTranslation();
    return (
        <>
            <TextField
                label={t('e2e.passphrase.new')}
                type='password'
                autoComplete='new-password'
                value={value}
                onChange={e => onValue(e.currentTarget.value)}
                description={t('e2e.passphrase.advice', { min: PASSPHRASE_MIN, max: PASSPHRASE_MAX })}
            />
            <TextField
                label={t('e2e.passphrase.confirm')}
                type='password'
                autoComplete='new-password'
                value={confirm}
                onChange={e => onConfirm(e.currentTarget.value)}
                error={error}
            />
        </>
    );
}

/** Returns the problem of a new passphrase and its confirmation, or null. */
export function newPassphraseProblem(t: TFunction, value: string, confirm: string): string | null {
    const n = [...value.normalize('NFKC')].length;
    if (n < PASSPHRASE_MIN || n > PASSPHRASE_MAX) {
        return t('e2e.error.passphraseLength', { min: PASSPHRASE_MIN, max: PASSPHRASE_MAX });
    }
    if (value !== confirm) {
        return t('e2e.passphrase.mismatch');
    }
    return null;
}

/**
 * Unlocks the end-to-end key of the user in this tab with the passphrase
 * or the recovery key. After a recovery key it asks for a new passphrase.
 * Once unlocked, it hands out the keys that others wait for and reports
 * how many it handed out. The key stays in the memory of the tab only.
 */
export function E2EUnlockDialog({
    open,
    onClose,
    onUnlocked,
    reason,
}: {
    open: boolean;
    onClose: () => void;
    onUnlocked?: (u: UnlockedKey) => void;
    /** Why the key is asked for, shown above the fields. */
    reason?: string;
}) {
    const { t } = useTranslation();
    const toast = useToast();
    const [method, setMethod] = useState<UnlockMethod>('passphrase');
    const [secret, setSecret] = useState('');
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState<string | null>(null);
    const [renew, setRenew] = useState<{ key: UserE2EKey; unlocked: UnlockedKey } | null>(null);
    const [next, setNext] = useState('');
    const [confirm, setConfirm] = useState('');

    const reset = () => {
        setSecret('');
        setError(null);
        setRenew(null);
        setNext('');
        setConfirm('');
        setMethod('passphrase');
    };
    const close = () => {
        reset();
        onClose();
    };
    const finish = (u: UnlockedKey) => {
        reset();
        onUnlocked?.(u);
        onClose();
        void distributePendingShares().then(
            r => {
                if (r.groupKeys > 0 || r.shares > 0) {
                    toast.success(t('e2e.shared', { keys: r.groupKeys, shares: r.shares }));
                }
            },
            () => {}
        );
    };

    const unlock = async () => {
        if (secret === '') {
            setError(method === 'passphrase' ? t('e2e.unlock.enterPassphrase') : t('e2e.unlock.enterRecoveryKey'));
            return;
        }
        setBusy(true);
        setError(null);
        try {
            const key = await fetchMyKey();
            if (key === null) {
                setError(t('e2e.unlock.noKey'));
                return;
            }
            const u = await unlockMyKey(key, method, secret);
            if (method === 'recovery') {
                setRenew({ key, unlocked: u });
                setSecret('');
                return;
            }
            finish(u);
        } catch (e) {
            setError(unlockErrorText(t, method, e));
        } finally {
            setBusy(false);
        }
    };

    const savePassphrase = async () => {
        if (renew === null) {
            return;
        }
        const problem = newPassphraseProblem(t, next, confirm);
        if (problem !== null) {
            setError(problem);
            return;
        }
        setBusy(true);
        setError(null);
        try {
            await changePassphrase(renew.key, next);
            toast.success(t('e2e.passphrase.changed'));
            finish(renew.unlocked);
        } catch (e) {
            setError(e2eErrorMessage(t, e));
        } finally {
            setBusy(false);
        }
    };

    if (renew !== null) {
        return (
            <Dialog
                open={open}
                title={t('e2e.unlock.newPassphraseTitle')}
                onClose={() => {}}
                onSubmit={e => {
                    e.preventDefault();
                    void savePassphrase();
                }}
                footer={
                    <Button variant='primary' type='submit' busy={busy}>
                        {t('e2e.passphrase.save')}
                    </Button>
                }
            >
                <p className='text-base'>{t('e2e.unlock.newPassphraseText')}</p>
                <NewPassphraseFields
                    value={next}
                    confirm={confirm}
                    onValue={setNext}
                    onConfirm={setConfirm}
                    error={error}
                />
                {busy && <p className='text-sm text-muted'>{t('e2e.unlock.slow')}</p>}
            </Dialog>
        );
    }

    return (
        <Dialog
            open={open}
            title={t('e2e.unlock.title')}
            onClose={close}
            onSubmit={e => {
                e.preventDefault();
                void unlock();
            }}
            footer={
                <>
                    <Button onClick={close}>{t('common.cancel')}</Button>
                    <Button variant='primary' type='submit' busy={busy}>
                        {t('e2e.unlock.submit')}
                    </Button>
                </>
            }
        >
            {reason !== undefined && <InlineAlert tone='info'>{reason}</InlineAlert>}
            {method === 'passphrase' ? (
                <TextField
                    label={t('e2e.passphrase.label')}
                    type='password'
                    autoComplete='off'
                    value={secret}
                    onChange={e => setSecret(e.currentTarget.value)}
                    error={error}
                    data-autofocus
                />
            ) : (
                <TextField
                    label={t('e2e.recovery.label')}
                    autoComplete='off'
                    spellCheck={false}
                    autoCapitalize='none'
                    value={secret}
                    onChange={e => setSecret(e.currentTarget.value)}
                    description={t('e2e.recovery.inputHelp')}
                    error={error}
                    data-autofocus
                />
            )}
            <button
                type='button'
                className={`text-base ${TEXT_LINK}`}
                onClick={() => {
                    setMethod(method === 'passphrase' ? 'recovery' : 'passphrase');
                    setSecret('');
                    setError(null);
                }}
            >
                {method === 'passphrase' ? t('e2e.unlock.useRecoveryKey') : t('e2e.unlock.usePassphrase')}
            </button>
            <p className='text-sm text-muted'>{busy ? t('e2e.unlock.slow') : t('e2e.unlock.tabOnly')}</p>
        </Dialog>
    );
}

/**
 * Returns a function that asks the user to unlock the end-to-end key and
 * resolves with the unlocked key, or null when the user cancels, and the
 * dialog to render for it.
 */
export function useUnlockPrompt(): {
    ask: (reason?: string) => Promise<UnlockedKey | null>;
    dialog: ReactNode;
} {
    const [pending, setPending] = useState<{ reason?: string; resolve: (u: UnlockedKey | null) => void } | null>(null);
    const ask = (reason?: string) => new Promise<UnlockedKey | null>(resolve => setPending({ reason, resolve }));
    const dialog = (
        <E2EUnlockDialog
            open={pending !== null}
            reason={pending?.reason}
            onClose={() => {
                pending?.resolve(null);
                setPending(null);
            }}
            onUnlocked={u => {
                pending?.resolve(u);
                setPending(null);
            }}
        />
    );
    return { ask, dialog };
}
