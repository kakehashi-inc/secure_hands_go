import { useEffect, useState } from 'react';
import type { TFunction } from 'i18next';
import { useTranslation } from 'react-i18next';
import { useSystemConfig } from '../../api/system';
import type { UserE2EKey } from '../../api/types';
import { Button } from '../../components/Button';
import { ConfirmDialog } from '../../components/ConfirmDialog';
import { Dialog } from '../../components/Dialog';
import { E2EUnlockDialog, NewPassphraseFields, newPassphraseProblem } from '../../components/E2EUnlockDialog';
import { InlineAlert } from '../../components/InlineAlert';
import { LoadError, Skeleton } from '../../components/Loading';
import { RecoveryKeyDialog } from '../../components/RecoveryKeyDialog';
import { CARD } from '../../components/styles';
import { DetailTime } from '../../components/TimeText';
import { useToast } from '../../components/Toast';
import { lockE2E, useUnlocked } from '../../e2e/keyState';
import { distributePendingShares, type ShareResult } from '../../e2e/pendingShares';
import { e2eCryptoAvailable } from '../../e2e/save';
import { changePassphrase, createMyKey, resetMyKey, rotateRecoveryKey, useMyKey } from '../../e2e/userKeys';
import { useDocumentTitle } from '../../hooks/useDocumentTitle';
import { e2eErrorMessage } from '../../lib/errors';
import { useMe } from '../../session/session';
import { GroupKeysSection } from './GroupKeysSection';

/** Returns the toast text of a round of handing out keys. */
export function sharedText(t: TFunction, r: ShareResult): string {
    if (r.groupKeys === 0 && r.shares === 0) {
        return r.failed > 0 ? t('e2e.shareFailed', { n: r.failed }) : t('e2e.nothingToShare');
    }
    return t('e2e.shared', { keys: r.groupKeys, shares: r.shares });
}

/** The form that makes the first end-to-end key and hands its recovery key to onCreated. */
function CreateKeySection({ onCreated }: { onCreated: (recoveryKey: string) => void }) {
    const { t } = useTranslation();
    const [value, setValue] = useState('');
    const [confirm, setConfirm] = useState('');
    const [error, setError] = useState<string | null>(null);
    const [busy, setBusy] = useState(false);
    const submit = async () => {
        const problem = newPassphraseProblem(t, value, confirm);
        if (problem !== null) {
            setError(problem);
            return;
        }
        setBusy(true);
        setError(null);
        try {
            const recoveryKey = await createMyKey(value);
            setValue('');
            setConfirm('');
            onCreated(recoveryKey);
        } catch (e) {
            setError(e2eErrorMessage(t, e));
        } finally {
            setBusy(false);
        }
    };
    return (
        <section className={`space-y-4 p-5 ${CARD}`}>
            <h2 className='text-lg font-semibold'>{t('e2e.create.title')}</h2>
            <p className='text-sm'>{t('e2e.create.text')}</p>
            <form
                noValidate
                className='max-w-md space-y-4'
                onSubmit={e => {
                    e.preventDefault();
                    void submit();
                }}
            >
                <NewPassphraseFields
                    value={value}
                    confirm={confirm}
                    onValue={setValue}
                    onConfirm={setConfirm}
                    error={error}
                />
                <Button variant='primary' type='submit' busy={busy} icon='key'>
                    {t('e2e.create.submit')}
                </Button>
                {busy && <p className='text-xs text-muted'>{t('e2e.unlock.slow')}</p>}
            </form>
        </section>
    );
}

/** The dialog that wraps the unlocked UMK with a new passphrase. */
function PassphraseDialog({ open, k, onClose }: { open: boolean; k: UserE2EKey; onClose: () => void }) {
    const { t } = useTranslation();
    const toast = useToast();
    const [value, setValue] = useState('');
    const [confirm, setConfirm] = useState('');
    const [error, setError] = useState<string | null>(null);
    const [busy, setBusy] = useState(false);
    const close = () => {
        setValue('');
        setConfirm('');
        setError(null);
        onClose();
    };
    const submit = async () => {
        const problem = newPassphraseProblem(t, value, confirm);
        if (problem !== null) {
            setError(problem);
            return;
        }
        setBusy(true);
        setError(null);
        try {
            await changePassphrase(k, value);
            toast.success(t('e2e.passphrase.changed'));
            close();
        } catch (e) {
            setError(e2eErrorMessage(t, e));
        } finally {
            setBusy(false);
        }
    };
    return (
        <Dialog
            open={open}
            title={t('e2e.passphrase.changeTitle')}
            onClose={close}
            onSubmit={e => {
                e.preventDefault();
                void submit();
            }}
            footer={
                <>
                    <Button onClick={close}>{t('common.cancel')}</Button>
                    <Button variant='primary' type='submit' busy={busy}>
                        {t('e2e.passphrase.save')}
                    </Button>
                </>
            }
        >
            <p className='text-sm'>{t('e2e.passphrase.changeText')}</p>
            <NewPassphraseFields
                value={value}
                confirm={confirm}
                onValue={setValue}
                onConfirm={setConfirm}
                error={error}
            />
            {busy && <p className='text-xs text-muted'>{t('e2e.unlock.slow')}</p>}
        </Dialog>
    );
}

/** The state of the key, unlocking in this tab, and the operations on the key. */
function KeySection({ k }: { k: UserE2EKey }) {
    const { t } = useTranslation();
    const me = useMe();
    const toast = useToast();
    const unlocked = useUnlocked();
    const open = unlocked !== null && unlocked.userKeyId === k.user_key_id;
    const [unlocking, setUnlocking] = useState(false);
    const [changing, setChanging] = useState(false);
    const [rotating, setRotating] = useState(false);
    const [resetting, setResetting] = useState(false);
    const [recoveryKey, setRecoveryKey] = useState<string | null>(null);
    const [sharing, setSharing] = useState(false);

    useEffect(() => {
        if (unlocked !== null && unlocked.userKeyId !== k.user_key_id) {
            lockE2E();
        }
    }, [unlocked, k.user_key_id]);

    const share = async () => {
        setSharing(true);
        try {
            toast.success(sharedText(t, await distributePendingShares()));
        } catch (e) {
            toast.error(e2eErrorMessage(t, e));
        } finally {
            setSharing(false);
        }
    };

    return (
        <section className={`space-y-4 p-5 ${CARD}`}>
            <h2 className='text-lg font-semibold'>{t('e2e.key.title')}</h2>
            <dl className='grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-2 text-sm'>
                <dt className='text-muted'>{t('e2e.key.fingerprint')}</dt>
                <dd className='font-mono break-all' data-testid='e2e-fingerprint'>
                    {k.fingerprint}
                </dd>
                <dt className='text-muted'>{t('e2e.key.created')}</dt>
                <dd>
                    <DetailTime value={k.created_at} timeZone={me.timezone} />
                </dd>
                <dt className='text-muted'>{t('e2e.key.updated')}</dt>
                <dd>
                    <DetailTime value={k.updated_at} timeZone={me.timezone} />
                </dd>
                <dt className='text-muted'>{t('e2e.key.state')}</dt>
                <dd data-testid='e2e-state'>{open ? t('e2e.key.unlocked') : t('e2e.key.locked')}</dd>
            </dl>
            <p className='text-xs text-muted'>{t('e2e.unlock.tabOnly')}</p>
            <div className='flex flex-wrap gap-2'>
                {open ? (
                    <Button icon='lock' onClick={lockE2E}>
                        {t('e2e.key.lock')}
                    </Button>
                ) : (
                    <Button variant='primary' icon='lock_open' onClick={() => setUnlocking(true)}>
                        {t('e2e.unlock.submit')}
                    </Button>
                )}
                <Button icon='password' disabled={!open} onClick={() => setChanging(true)}>
                    {t('e2e.passphrase.changeTitle')}
                </Button>
                <Button icon='key' disabled={!open} onClick={() => setRotating(true)}>
                    {t('e2e.recovery.rotate')}
                </Button>
                <Button icon='share' disabled={!open} busy={sharing} onClick={() => void share()}>
                    {t('e2e.shareKeys')}
                </Button>
            </div>
            {!open && <p className='text-xs text-muted'>{t('e2e.key.unlockFirst')}</p>}

            <div className='space-y-2 border-t border-line pt-4'>
                <h3 className='font-medium'>{t('e2e.reset.title')}</h3>
                <p className='text-sm text-muted'>{t('e2e.reset.text')}</p>
                <Button variant='danger' icon='restart_alt' onClick={() => setResetting(true)}>
                    {t('e2e.reset.button')}
                </Button>
            </div>

            <E2EUnlockDialog open={unlocking} onClose={() => setUnlocking(false)} />
            <PassphraseDialog open={changing} k={k} onClose={() => setChanging(false)} />
            <ConfirmDialog
                open={rotating}
                title={t('e2e.recovery.rotate')}
                confirmLabel={t('e2e.recovery.rotateConfirm')}
                onClose={() => setRotating(false)}
                onConfirm={async () => setRecoveryKey(await rotateRecoveryKey(k))}
            >
                {t('e2e.recovery.rotateText')}
            </ConfirmDialog>
            <ConfirmDialog
                open={resetting}
                danger
                title={t('e2e.reset.title')}
                confirmLabel={t('e2e.reset.button')}
                onClose={() => setResetting(false)}
                onConfirm={resetMyKey}
            >
                <p>{t('e2e.reset.confirm')}</p>
            </ConfirmDialog>
            <RecoveryKeyDialog recoveryKey={recoveryKey} onDone={() => setRecoveryKey(null)} />
        </section>
    );
}

/**
 * /account/e2e: the end-to-end key of the user and the keys of the user's
 * groups. The recovery key of a new key is shown here, so the dialog stays
 * open while the page switches from the form to the new key.
 */
export function E2EKeyPage() {
    const { t } = useTranslation();
    useDocumentTitle(t('page.e2e'));
    const toast = useToast();
    const config = useSystemConfig();
    const key = useMyKey();
    const [recoveryKey, setRecoveryKey] = useState<string | null>(null);
    if (!e2eCryptoAvailable()) {
        return <InlineAlert tone='warning'>{t('e2e.httpUnavailable')}</InlineAlert>;
    }
    if (key.error !== undefined && key.data === undefined) {
        return <LoadError error={key.error} retry={key.refetch} />;
    }
    if (key.data === undefined || config.data === undefined) {
        return <Skeleton lines={4} />;
    }
    const siteOff = config.data.encryption.e2e === 'unavailable';
    return (
        <div className='space-y-6'>
            <p className='text-sm text-muted'>{t('e2e.intro')}</p>
            {siteOff && <InlineAlert tone='info'>{t('e2e.siteOff')}</InlineAlert>}
            {key.data === null ? (
                !siteOff && <CreateKeySection onCreated={setRecoveryKey} />
            ) : (
                <>
                    <KeySection k={key.data} />
                    <GroupKeysSection />
                </>
            )}
            <RecoveryKeyDialog
                recoveryKey={recoveryKey}
                onDone={() => {
                    setRecoveryKey(null);
                    key.refetch();
                    void distributePendingShares().then(
                        r => {
                            if (r.groupKeys > 0 || r.shares > 0) {
                                toast.success(sharedText(t, r));
                            }
                        },
                        () => {}
                    );
                }}
            />
        </div>
    );
}
