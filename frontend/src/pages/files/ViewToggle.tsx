import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import { FOCUS_RING, SEGMENTS, segmentClass } from '../../components/styles';
import { RECEIVED_VIEW } from '../../lib/receivedQuery';

/** The switch between the sent and the received files of /files. */
export function ViewToggle({ received }: { received: boolean }) {
    const { t } = useTranslation();
    return (
        <nav aria-label={t('received.toggle')}>
            <ul className={SEGMENTS}>
                <li className='flex'>
                    <Link
                        to='/files'
                        className={`${segmentClass(!received)} ${FOCUS_RING}`}
                        aria-current={received ? undefined : 'page'}
                    >
                        {t('received.sent')}
                    </Link>
                </li>
                <li className='flex'>
                    <Link
                        to={{ pathname: '/files', search: `view=${RECEIVED_VIEW}` }}
                        className={`${segmentClass(received)} ${FOCUS_RING}`}
                        aria-current={received ? 'page' : undefined}
                    >
                        {t('received.received')}
                    </Link>
                </li>
            </ul>
        </nav>
    );
}
