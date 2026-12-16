import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import { Icon } from '../../components/Icon';
import { FOCUS_RING } from '../../components/styles';
import { RECEIVED_VIEW } from '../../lib/receivedQuery';

const ITEM = `inline-flex items-center gap-1.5 rounded-md px-3 py-1.5 text-sm font-medium transition-colors ${FOCUS_RING}`;

function itemClass(on: boolean): string {
    return `${ITEM} ${on ? 'bg-surface text-ink shadow-sm' : 'text-muted hover:text-ink'}`;
}

/** The switch between the sent and the received files of /files. */
export function ViewToggle({ received }: { received: boolean }) {
    const { t } = useTranslation();
    return (
        <nav aria-label={t('received.toggle')} className='mb-6'>
            <ul className='inline-flex gap-1 rounded-lg border border-line bg-subtle p-1'>
                <li>
                    <Link to='/files' className={itemClass(!received)} aria-current={received ? undefined : 'page'}>
                        <Icon name='outbox' className='text-base' />
                        {t('received.sent')}
                    </Link>
                </li>
                <li>
                    <Link
                        to={{ pathname: '/files', search: `view=${RECEIVED_VIEW}` }}
                        className={itemClass(received)}
                        aria-current={received ? 'page' : undefined}
                    >
                        <Icon name='move_to_inbox' className='text-base' />
                        {t('received.received')}
                    </Link>
                </li>
            </ul>
        </nav>
    );
}
