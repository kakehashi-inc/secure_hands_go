import { useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import { api, isApiError } from '../api/client';
import { invalidate, useQuery } from '../api/query';
import type { ApiKey, ApiKeyPage } from '../api/types';
import { errorMessage, fieldErrors } from '../lib/errors';
import { Button } from './Button';
import { TextField } from './Field';
import { InlineAlert } from './InlineAlert';
import { TEXT_LINK } from './styles';

/** How many pages of API keys are counted at most. */
const MAX_KEY_PAGES = 20;

/** Reads every API key of the signed-in user. */
async function readOwnKeys(): Promise<ApiKey[]> {
    const keys: ApiKey[] = [];
    let cursor: string | null = null;
    for (let i = 0; i < MAX_KEY_PAGES; i++) {
        const page: ApiKeyPage = await api<ApiKeyPage>('/api-keys', { query: { limit: 200, cursor } });
        keys.push(...page.items);
        cursor = page.next_cursor;
        if (cursor === null) {
            break;
        }
    }
    return keys;
}

/**
 * The number of active API keys of the user after a password change, with
 * the note that the keys stay valid.
 */
function ActiveKeysNotice() {
    const { t } = useTranslation();
    const { data } = useQuery('api-keys?all-own', readOwnKeys);
    if (data === undefined) {
        return null;
    }
    const count = data.filter(k => k.status === 'active').length;
    if (count === 0) {
        return <p className='text-sm text-muted'>{t('password.noActiveKeys')}</p>;
    }
    return (
        <p className='text-sm'>
            {t('password.activeKeys', { count })}{' '}
            <Link to='/api-keys' className={TEXT_LINK}>
                {t('password.reviewKeys')}
            </Link>
        </p>
    );
}

/**
 * The form that changes the password of the signed-in user (POST
 * /me/password): the current password and the new one twice. After the
 * change it shows the number of active API keys; onDone runs then.
 */
export function PasswordChangeForm({ onDone }: { onDone?: () => void }) {
    const { t } = useTranslation();
    const [current, setCurrent] = useState('');
    const [next, setNext] = useState('');
    const [confirm, setConfirm] = useState('');
    const [errors, setErrors] = useState<Record<string, string | undefined>>({});
    const [error, setError] = useState<string | null>(null);
    const [busy, setBusy] = useState(false);
    const [done, setDone] = useState(false);

    const submit = async (e: FormEvent) => {
        e.preventDefault();
        const local = {
            current_password: current === '' ? t('validation.required') : undefined,
            new_password: next === '' ? t('validation.required') : undefined,
            confirm: confirm !== next ? t('password.mismatch') : undefined,
        };
        setErrors(local);
        if (local.current_password || local.new_password || local.confirm) {
            return;
        }
        setBusy(true);
        setError(null);
        try {
            await api('/me/password', { method: 'POST', body: { current_password: current, new_password: next } });
            setCurrent('');
            setNext('');
            setConfirm('');
            setDone(true);
            invalidate('me');
            onDone?.();
        } catch (err) {
            if (isApiError(err, 'reauth_failed')) {
                setErrors({ current_password: t('password.currentWrong') });
            } else if (isApiError(err, 'validation_failed')) {
                setErrors(fieldErrors(t, err, { new_password: 'password' }));
            } else {
                setError(errorMessage(t, err));
            }
        } finally {
            setBusy(false);
        }
    };

    if (done) {
        return (
            <div className='space-y-3'>
                <InlineAlert tone='success' live>
                    {t('password.changed')}
                </InlineAlert>
                <ActiveKeysNotice />
            </div>
        );
    }
    return (
        <form noValidate onSubmit={e => void submit(e)} className='space-y-4'>
            <TextField
                label={t('password.current')}
                type='password'
                autoComplete='current-password'
                value={current}
                onChange={e => setCurrent(e.currentTarget.value)}
                error={errors.current_password}
            />
            <TextField
                label={t('password.new')}
                type='password'
                autoComplete='new-password'
                value={next}
                onChange={e => setNext(e.currentTarget.value)}
                error={errors.new_password}
                description={t('password.rule')}
            />
            <TextField
                label={t('password.confirm')}
                type='password'
                autoComplete='new-password'
                value={confirm}
                onChange={e => setConfirm(e.currentTarget.value)}
                error={errors.confirm}
            />
            {error !== null && (
                <InlineAlert tone='danger' live>
                    {error}
                </InlineAlert>
            )}
            <Button type='submit' variant='primary' busy={busy}>
                {t('password.submit')}
            </Button>
        </form>
    );
}
