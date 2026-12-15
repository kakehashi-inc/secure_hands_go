import { useTranslation } from 'react-i18next';
import { useNow } from '../hooks/useNow';
import { formatDetailDateTime, formatListDateTime, formatRelative, type DateInput } from '../i18n/format';

function iso(value: DateInput): string {
    return new Date(value).toISOString().replace(/\.\d{3}Z$/, 'Z');
}

/**
 * A time as a <time> element in the list format of timeZone, with the
 * detail format as its title.
 */
export function ListTime({ value, timeZone }: { value: DateInput; timeZone: string }) {
    const { i18n } = useTranslation();
    return (
        <time dateTime={iso(value)} title={formatDetailDateTime(value, i18n.language, timeZone)}>
            {formatListDateTime(value, timeZone)}
        </time>
    );
}

/** A time in the detail format of the language in timeZone. */
export function DetailTime({ value, timeZone }: { value: DateInput; timeZone: string }) {
    const { i18n } = useTranslation();
    return <time dateTime={iso(value)}>{formatDetailDateTime(value, i18n.language, timeZone)}</time>;
}

/**
 * A time relative to now (such as "in 3 hours") that keeps itself up to
 * date, with the detail format as its title.
 */
export function RelativeTime({ value, timeZone }: { value: DateInput; timeZone: string }) {
    const { i18n } = useTranslation();
    const now = useNow();
    return (
        <time dateTime={iso(value)} title={formatDetailDateTime(value, i18n.language, timeZone)}>
            {formatRelative(value, i18n.language, timeZone, now)}
        </time>
    );
}
