import { useTranslation } from 'react-i18next';
import { DateTimeField, DateTimeNote } from '../../../components/DateTimeField';
import { RangeFields } from '../../../components/RangeFields';
import type { DateTimeValue } from '../../../lib/dateTimeInput';

/** The start and the end of a period, with the time zone that both are read in. */
export function PeriodFields({
    from,
    to,
    onFrom,
    onTo,
    timeZone,
    errors,
}: {
    from: DateTimeValue;
    to: DateTimeValue;
    onFrom: (value: DateTimeValue) => void;
    onTo: (value: DateTimeValue) => void;
    timeZone: string;
    errors: { from?: string; to?: string };
}) {
    const { t } = useTranslation();
    return (
        <div>
            <RangeFields
                kind='dateTime'
                from={
                    <DateTimeField
                        legend={t('dateInput.from')}
                        hideLegend
                        hideZone
                        value={from}
                        onChange={onFrom}
                        timeZone={timeZone}
                        error={errors.from}
                        missingTime='start'
                    />
                }
                to={
                    <DateTimeField
                        legend={t('dateInput.to')}
                        hideLegend
                        hideZone
                        value={to}
                        onChange={onTo}
                        timeZone={timeZone}
                        error={errors.to}
                    />
                }
            />
            <p className='mt-1 text-sm text-muted' aria-hidden='true'>
                <DateTimeNote timeZone={timeZone} />
            </p>
        </div>
    );
}
