import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { isApiError } from '../api/client';
import { errorMessage } from '../lib/errors';
import { Button } from './Button';
import { InlineAlert } from './InlineAlert';

/** How long a load runs before its placeholder shows, in milliseconds. */
export const SKELETON_DELAY_MS = 300;

/** Reports whether active has been true for SKELETON_DELAY_MS. */
export function useDelayedFlag(active: boolean, delay: number = SKELETON_DELAY_MS): boolean {
    const [shown, setShown] = useState(false);
    useEffect(() => {
        if (!active) {
            return;
        }
        const id = window.setTimeout(() => setShown(true), delay);
        return () => {
            window.clearTimeout(id);
            setShown(false);
        };
    }, [active, delay]);
    return active && shown;
}

/** The placeholder of content that is loading; it appears after 300 ms. */
export function Skeleton({ lines = 3 }: { lines?: number }) {
    const { t } = useTranslation();
    const shown = useDelayedFlag(true);
    if (!shown) {
        return null;
    }
    return (
        <div role='status' aria-label={t('common.loading')} className='space-y-3'>
            {Array.from({ length: lines }, (_, i) => (
                <div key={i} className='h-4 animate-pulse rounded bg-subtle' />
            ))}
        </div>
    );
}

/** The error of a read with a button that reads again. */
export function LoadError({ error, retry }: { error: unknown; retry: () => void }) {
    const { t } = useTranslation();
    return (
        <InlineAlert tone='danger' live>
            <p>{isApiError(error) ? errorMessage(t, error) : t('errors.loadFailed')}</p>
            <Button size='sm' className='mt-2' icon='refresh' onClick={retry}>
                {t('common.retry')}
            </Button>
        </InlineAlert>
    );
}
