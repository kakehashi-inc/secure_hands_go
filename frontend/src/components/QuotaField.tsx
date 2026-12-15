import { useTranslation } from 'react-i18next';
import { RadioGroup } from './Field';
import { INPUT } from './styles';

const UNITS = { MiB: 1024 ** 2, GiB: 1024 ** 3, TiB: 1024 ** 4 } as const;

/** A unit of the storage limit. */
export type QuotaUnit = keyof typeof UNITS;

/** The storage limit of a user form: the site setting, no limit, or an amount. */
export type QuotaValue =
    { mode: 'default' } | { mode: 'unlimited' } | { mode: 'custom'; amount: string; unit: QuotaUnit };

/** Returns the form value of quota_bytes (null is the site setting and 0 no limit). */
export function quotaValue(bytes: number | null): QuotaValue {
    if (bytes === null) {
        return { mode: 'default' };
    }
    if (bytes === 0) {
        return { mode: 'unlimited' };
    }
    const unit: QuotaUnit = bytes >= UNITS.TiB ? 'TiB' : bytes >= UNITS.GiB ? 'GiB' : 'MiB';
    return { mode: 'custom', amount: String(Math.round((bytes / UNITS[unit]) * 100) / 100), unit };
}

/**
 * Returns quota_bytes of value: null for the site setting, 0 for no limit,
 * the bytes of an amount, or undefined when the amount is not a positive
 * number.
 */
export function quotaBytes(value: QuotaValue): number | null | undefined {
    switch (value.mode) {
        case 'default':
            return null;
        case 'unlimited':
            return 0;
        case 'custom': {
            const n = Number(value.amount);
            if (value.amount.trim() === '' || !Number.isFinite(n) || n <= 0) {
                return undefined;
            }
            return Math.round(n * UNITS[value.unit]);
        }
    }
}

/** The storage limit of a user: the site setting, no limit, or an amount with its unit. */
export function QuotaField({
    value,
    onChange,
    error,
    name,
}: {
    value: QuotaValue;
    onChange: (value: QuotaValue) => void;
    error?: string | null;
    name: string;
}) {
    const { t } = useTranslation();
    const amount = value.mode === 'custom' ? value : { amount: '', unit: 'GiB' as QuotaUnit };
    return (
        <div>
            <RadioGroup<QuotaValue['mode']>
                legend={t('users.quota')}
                name={name}
                inline
                value={value.mode}
                onChange={mode => onChange(mode === 'custom' ? { mode, ...amount } : { mode })}
                options={[
                    { value: 'default', label: t('users.quotaDefault') },
                    { value: 'unlimited', label: t('users.quotaUnlimited') },
                    { value: 'custom', label: t('users.quotaCustom') },
                ]}
            />
            {value.mode === 'custom' && (
                <div className='mt-2 flex max-w-xs gap-2'>
                    <input
                        aria-label={t('users.quotaAmount')}
                        inputMode='decimal'
                        className={INPUT}
                        value={value.amount}
                        aria-invalid={error ? true : undefined}
                        onChange={e => onChange({ ...value, amount: e.currentTarget.value })}
                    />
                    <select
                        aria-label={t('users.quotaUnit')}
                        className={`${INPUT} w-28`}
                        value={value.unit}
                        onChange={e => onChange({ ...value, unit: e.currentTarget.value as QuotaUnit })}
                    >
                        {Object.keys(UNITS).map(u => (
                            <option key={u} value={u}>
                                {u}
                            </option>
                        ))}
                    </select>
                </div>
            )}
            {error && <p className='mt-1 text-xs font-medium text-danger'>{error}</p>}
        </div>
    );
}
