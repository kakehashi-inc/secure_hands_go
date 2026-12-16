import { useTranslation } from 'react-i18next';
import type { E2EStatus } from '../api/types';
import { Badge, type BadgeTone } from './Badge';

const TONE: Record<E2EStatus, BadgeTone> = {
    ready: 'success',
    awaiting_share: 'warning',
    no_e2e_key: 'neutral',
    no_group_key: 'neutral',
};

/** The state of the wraps of a key for a recipient: handed over, waiting, or without the key to wrap for. */
export function E2EStatusBadge({ status }: { status: E2EStatus }) {
    const { t } = useTranslation();
    return <Badge tone={TONE[status]}>{t(`e2e.status.${status}`)}</Badge>;
}
