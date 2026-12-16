import { useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { api } from '../../api/client';
import { invalidate, useQuery } from '../../api/query';
import { requestKey } from '../../api/requests';
import type { FileRequest, KeyRecipient, KeyRecipientList } from '../../api/types';
import { Button } from '../../components/Button';
import { ConfirmDialog } from '../../components/ConfirmDialog';
import { E2EStatusBadge } from '../../components/E2EStatusBadge';
import { useUnlockPrompt } from '../../components/E2EUnlockDialog';
import { InlineAlert } from '../../components/InlineAlert';
import { LoadError, Skeleton } from '../../components/Loading';
import { Section } from '../../components/PageHeader';
import { useToast } from '../../components/Toast';
import { getUnlocked, useUnlocked } from '../../e2e/keyState';
import { distributePendingShares, type ShareResult } from '../../e2e/pendingShares';
import { afterLinkKey, existingRecipients, linkKeyFor } from '../../e2e/requestE2E';
import { e2eCryptoAvailable } from '../../e2e/save';
import { errorMessage } from '../../lib/errors';
import { isAdmin, useMe } from '../../session/session';

/** The name of a recipient of the link key; a user hidden from the viewer has none. */
function RecipientName({ r }: { r: KeyRecipient }) {
    const { t } = useTranslation();
    if (r.kind === 'group') {
        return <>{t('requests.keys.group', { name: r.group?.name ?? '' })}</>;
    }
    return r.user === undefined ? (
        <span className='text-muted'>{t('requests.keys.hiddenUser')}</span>
    ) : (
        <>{r.user.display_name}</>
    );
}

/**
 * The key of an end-to-end link: its fingerprint, the recipients with the
 * state of their wraps, the handing of the key to the waiting recipients
 * (also done once when the page opens with the E2E key unlocked) and, for
 * the owner and admins, the making of a new key.
 */
export function RequestKeysSection({ request, manage }: { request: FileRequest; manage: boolean }) {
    const { t } = useTranslation();
    const me = useMe();
    const toast = useToast();
    const unlocked = useUnlocked();
    const unlock = useUnlockPrompt();
    const [busy, setBusy] = useState(false);
    const [rekey, setRekey] = useState(false);
    const recipientsKey = `${requestKey(request.id)}/key-recipients`;
    const { data, error, refetch } = useQuery<KeyRecipientList>(recipientsKey, () =>
        api<KeyRecipientList>(`/file-requests/${request.id}/key-recipients`)
    );

    const report = (r: ShareResult, quiet: boolean) => {
        if (r.groupKeys > 0 || r.shares > 0) {
            toast.success(t('e2e.shared', { keys: r.groupKeys, shares: r.shares }));
        } else if (!quiet) {
            toast.success(t('e2e.nothingToShare'));
        }
        if (r.failed > 0) {
            toast.error(t('e2e.shareFailed', { n: r.failed }));
        }
        invalidate(recipientsKey);
    };

    // Hands the key over once when the page opens, or when the key gets unlocked on it.
    const handed = useRef<number | null>(null);
    useEffect(() => {
        if (unlocked === null || handed.current === unlocked.userKeyId || !e2eCryptoAvailable()) {
            return;
        }
        handed.current = unlocked.userKeyId;
        distributePendingShares(request.id).then(
            r => report(r, true),
            () => {}
        );
        // report only reads stable values of this render.
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [unlocked, request.id]);

    const share = async () => {
        if (getUnlocked() === null && (await unlock.ask()) === null) {
            return;
        }
        setBusy(true);
        try {
            report(await distributePendingShares(request.id), false);
        } catch (e) {
            toast.error(errorMessage(t, e));
        } finally {
            setBusy(false);
        }
    };

    const makeKey = async () => {
        const u = getUnlocked() ?? (await unlock.ask(t('requests.form.e2eUnlock')));
        if (u === null) {
            return;
        }
        const key = await linkKeyFor(
            await existingRecipients(request, { id: me.id, groupIds: me.groups.map(g => g.id), admin: isAdmin(me) }),
            u
        );
        const rotated = await api<FileRequest>(`/file-requests/${request.id}/keys`, {
            method: 'POST',
            body: { e2e_key: key.input },
        });
        invalidate('requests');
        invalidate(requestKey(request.id));
        toast.success(t('requests.keys.rekeyed'));
        const r = await afterLinkKey(rotated, key.pair).catch(() => null);
        if (r !== null) {
            report(r, true);
        }
    };

    return (
        <Section title={t('requests.keys.title')} description={t('requests.keys.help')}>
            <div className='space-y-3'>
                {request.e2e_rekey_suggested_at !== null && (
                    <InlineAlert tone='warning'>{t('requests.keys.rekeySuggested')}</InlineAlert>
                )}
                <p className='text-sm'>
                    <span className='text-muted'>{t('e2e.key.fingerprint')}: </span>
                    {request.e2e_key === null ? (
                        <span className='text-muted'>{t('requests.keys.noKey')}</span>
                    ) : (
                        <code className='break-all' data-testid='request-key-fingerprint'>
                            {request.e2e_key.fingerprint}
                        </code>
                    )}
                </p>
                {error !== undefined && data === undefined && <LoadError error={error} retry={refetch} />}
                {data === undefined && error === undefined && <Skeleton lines={2} />}
                {data !== undefined && (
                    <ul className='divide-y divide-line rounded-md border border-line text-sm'>
                        {data.items.map((r, i) => (
                            <li key={i} className='flex flex-wrap items-center justify-between gap-2 px-3 py-2'>
                                <span className='min-w-0 break-words' dir='auto'>
                                    <RecipientName r={r} />{' '}
                                    <span className='text-xs text-muted'>{t(`requests.keys.source.${r.source}`)}</span>
                                </span>
                                <E2EStatusBadge status={r.e2e_status} />
                            </li>
                        ))}
                    </ul>
                )}
                {e2eCryptoAvailable() && (
                    <div className='flex flex-wrap gap-2'>
                        <Button icon='key' busy={busy} onClick={() => void share()}>
                            {t('e2e.shareKeys')}
                        </Button>
                        {manage && (
                            <Button icon='autorenew' onClick={() => setRekey(true)}>
                                {t('requests.keys.rekey')}
                            </Button>
                        )}
                    </div>
                )}
            </div>
            <ConfirmDialog
                open={rekey}
                title={t('requests.keys.rekey')}
                confirmLabel={t('requests.keys.rekey')}
                onClose={() => setRekey(false)}
                onConfirm={makeKey}
            >
                {t('requests.keys.rekeyText')}
            </ConfirmDialog>
            {unlock.dialog}
        </Section>
    );
}
