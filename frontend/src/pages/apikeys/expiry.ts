// The earlier expiry of an API key entered in its edit dialog.
import { readDateTime, type DateTimeProblem, type DateTimeValue } from '../../lib/dateTimeInput';

/** Why an entered expiry of an API key cannot be used. */
export type ExpiryProblem = DateTimeProblem | 'tooLate' | 'tooSoon';

/**
 * Reads v in timeZone as the new expiry of a key that expires at current,
 * at now (milliseconds): it must be later than now and not later than
 * current, since an expiry can only be moved earlier.
 */
export function shortenedExpiry(
    v: DateTimeValue,
    timeZone: string,
    current: string,
    now: number
): Date | ExpiryProblem {
    const at = readDateTime(v, timeZone);
    if (!(at instanceof Date)) {
        return at;
    }
    if (at.getTime() > Date.parse(current)) {
        return 'tooLate';
    }
    return at.getTime() <= now ? 'tooSoon' : at;
}
