import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import { useUnlocked } from '../e2e/keyState';
import { e2eCryptoAvailable } from '../e2e/save';
import { indexQuery, searchE2EIndex, type IndexSearch } from '../e2e/search';
import { useMyKey } from '../e2e/userKeys';
import { formatBytes, formatNumber } from '../i18n/format';
import { errorMessage } from '../lib/errors';
import { useMe } from '../session/session';
import { Button } from './Button';
import { useUnlockPrompt } from './E2EUnlockDialog';
import { InlineAlert } from './InlineAlert';
import { Skeleton } from './Loading';
import { TEXT_LINK } from './styles';

/**
 * The end-to-end files of a list whose names match the keyword q, found in
 * the name index of the list and opened in this tab. Nothing is shown
 * without a keyword, without an E2E key or where the browser cannot
 * decrypt; a locked key offers to unlock it.
 */
export function E2ESearchResults({
    path,
    qs,
    q,
    requestIds = [],
    detailSearch,
}: {
    path: '/files/e2e-index' | '/received-files/e2e-index';
    /** The query string of the list. */
    qs: string;
    q: string;
    /** The links whose keys may open the received files of the list. */
    requestIds?: readonly number[];
    /** The query string kept when a file opens. */
    detailSearch: string;
}) {
    const { t, i18n } = useTranslation();
    const me = useMe();
    const myKey = useMyKey();
    const unlocked = useUnlocked();
    const unlock = useUnlockPrompt();
    const active = q.trim() !== '' && e2eCryptoAvailable() && myKey.data !== null && myKey.data !== undefined;
    const groupIds = me.groups.map(g => g.id).join(',');
    const links = [...new Set(requestIds)].sort((a, b) => a - b).join(',');
    const key = active && unlocked !== null ? `${path}?${qs}|${groupIds}|${links}|${unlocked.userKeyId}` : '';
    const [state, setState] = useState<{ key: string; value: IndexSearch | { error: unknown } } | null>(null);

    useEffect(() => {
        if (key === '') {
            return;
        }
        let stop = false;
        const ids = (s: string) => (s === '' ? [] : s.split(',').map(Number));
        searchE2EIndex(path, indexQuery(qs), q, { groupIds: ids(groupIds), requestIds: ids(links) }).then(
            value => !stop && setState({ key, value }),
            error => !stop && setState({ key, value: { error } })
        );
        return () => {
            stop = true;
        };
        // The key covers path, qs, q, the groups and the links.
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [key]);

    if (!active) {
        return null;
    }
    const lang = i18n.language;
    const result = state !== null && state.key === key ? state.value : null;
    return (
        <section className='space-y-2 rounded-md border border-line p-4' aria-live='polite'>
            <h2 className='text-sm font-semibold'>{t('e2eSearch.title')}</h2>
            {unlocked === null ? (
                <div className='space-y-2'>
                    <p className='text-sm text-muted'>{t('e2eSearch.locked')}</p>
                    <Button size='sm' icon='lock_open' onClick={() => void unlock.ask()}>
                        {t('e2e.file.unlock')}
                    </Button>
                </div>
            ) : result === null ? (
                <Skeleton lines={2} />
            ) : 'error' in result ? (
                <InlineAlert tone='danger'>{errorMessage(t, result.error)}</InlineAlert>
            ) : (
                <>
                    {result.hits.length === 0 ? (
                        <p className='text-sm text-muted'>{t('e2eSearch.none')}</p>
                    ) : (
                        <ul className='space-y-1 text-sm' data-testid='e2e-search-hits'>
                            {result.hits.map(h => (
                                <li key={h.id} className='flex min-w-0 items-baseline justify-between gap-3'>
                                    <Link
                                        to={{ pathname: `/files/${h.id}`, search: detailSearch }}
                                        className={`${TEXT_LINK} min-w-0 wrap-anywhere`}
                                        dir='auto'
                                    >
                                        {h.meta.name}
                                    </Link>
                                    <span className='shrink-0 text-sm text-muted'>
                                        {formatBytes(h.meta.size, lang)}
                                    </span>
                                </li>
                            ))}
                        </ul>
                    )}
                    {result.truncated && <p className='text-sm text-muted'>{t('e2eSearch.truncated')}</p>}
                    {result.unopened > 0 && (
                        <p className='text-sm text-muted'>
                            {t('e2eSearch.unopened', { n: formatNumber(result.unopened, lang) })}
                        </p>
                    )}
                </>
            )}
            {unlock.dialog}
        </section>
    );
}
