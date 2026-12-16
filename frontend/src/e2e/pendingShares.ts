// Handing out the keys that others wait for, with the unlocked user key:
// the first generation of the groups of the user that have none (or whose
// current one nobody holds), the current generation of a group to members
// that wait for it, and the link keys the user can open to the recipients
// that wait for them.
import { api } from '../api/client';
import { invalidate } from '../api/query';
import type { PendingShares } from '../api/types';
import { ensureGeneration, shareGroupKey } from './groupKeys';
import { getUnlocked } from './keyState';
import { shareRequestKey } from './requestKeys';

/** What one round of handing out did. */
export interface ShareResult {
    /** New first generations of group keys. */
    groupKeys: number;
    /** Wraps handed to members of groups and to recipients of links. */
    shares: number;
    /** Items that failed; they are tried again next time. */
    failed: number;
}

/** The longest number of pages one round reads. */
const MAX_PAGES = 50;

/** Returns the next page of the pending shares of the caller. */
function fetchPending(cursor: string | null): Promise<PendingShares> {
    return api<PendingShares>('/me/e2e-key/pending-shares', { query: { cursor } });
}

/**
 * Hands out every pending key that the unlocked user key reaches, or only
 * those of the link requestId when it is given. Nothing happens while the
 * user key is locked.
 */
export async function distributePendingShares(requestId?: number): Promise<ShareResult> {
    const result: ShareResult = { groupKeys: 0, shares: 0, failed: 0 };
    if (getUnlocked() === null) {
        return result;
    }
    const attempt = async (fn: () => Promise<number>, count: 'groupKeys' | 'shares') => {
        try {
            result[count] += await fn();
        } catch {
            result.failed++;
        }
    };
    let cursor: string | null = null;
    for (let page = 0; page < MAX_PAGES; page++) {
        const pending: PendingShares = await fetchPending(cursor);
        if (cursor === null && requestId === undefined) {
            const seen = new Set<number>();
            const needs: [readonly { id: number }[], 'first' | 'unheld'][] = [
                [pending.groups_without_key, 'first'],
                [pending.groups_without_holders, 'unheld'],
            ];
            for (const [groups, need] of needs) {
                for (const g of groups) {
                    if (!seen.has(g.id)) {
                        seen.add(g.id);
                        await attempt(async () => ((await ensureGeneration(g.id, need)).created ? 1 : 0), 'groupKeys');
                    }
                }
            }
            for (const g of pending.groups) {
                if (!seen.has(g.group_id)) {
                    await attempt(() => shareGroupKey(g.group_id, g.group_key_id, g.users), 'shares');
                }
            }
        }
        for (const r of pending.requests) {
            if (requestId === undefined || r.file_request_id === requestId) {
                await attempt(() => shareRequestKey(r.file_request_id, r.request_key_id, r.users, r.groups), 'shares');
            }
        }
        cursor = pending.next_cursor;
        if (cursor === null) {
            break;
        }
    }
    if (result.groupKeys > 0 || result.shares > 0) {
        invalidate('requests');
        invalidate('me');
    }
    return result;
}
