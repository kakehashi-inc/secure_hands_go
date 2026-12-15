/**
 * The name of the BroadcastChannel between the tabs of the site and of the
 * Web Lock of the tab that holds the event stream.
 */
export const EVENTS_CHANNEL = 'secure_hands.events';

/** A message between the tabs. */
export type TabMessage = { type: 'event'; kind: string; data: unknown } | { type: 'connected' } | { type: 'logout' };

/** Opens the channel between the tabs, or returns null when the browser has none. */
export function openTabChannel(): BroadcastChannel | null {
    return typeof BroadcastChannel === 'undefined' ? null : new BroadcastChannel(EVENTS_CHANNEL);
}
