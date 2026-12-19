import { useTranslation } from 'react-i18next';
import type { CopyState } from '../hooks/useCopy';

/** Announces the result of a copy; only a failure shows. */
export function CopyStatus({ state }: { state: CopyState }) {
    const { t } = useTranslation();
    return (
        <p role='status' className={state === 'failed' ? 'mt-1 text-sm text-danger' : 'sr-only'}>
            {state === 'none' ? '' : state === 'copied' ? t('common.copied') : t('common.copyFailed')}
        </p>
    );
}
