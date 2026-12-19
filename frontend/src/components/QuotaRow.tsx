import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { RadioRow } from './RadioRow';
import { INPUT_INLINE } from './styles';

const UNITS = { MiB: 1024 ** 2, GiB: 1024 ** 3, TiB: 1024 ** 4 } as const;

/** A unit of the storage limit. */
export type QuotaUnit = keyof typeof UNITS;

/** An amount as typed, with its unit. */
interface Amount {
    amount: string;
    unit: QuotaUnit;
}

/** The storage limit of a user form: the site setting, no limit, or an amount. */
export type QuotaValue = { mode: 'default' } | { mode: 'unlimited' } | ({ mode: 'custom' } & Amount);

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

/** The row of the storage limit of a user: the site setting, no limit, or an amount with its unit. */
export function QuotaRow({
    value,
    onChange,
    error = null,
}: {
    value: QuotaValue;
    onChange: (value: QuotaValue) => void;
    error?: string | null;
}) {
    const { t } = useTranslation();
    const [amount, setAmount] = useState<Amount>(value.mode === 'custom' ? value : { amount: '', unit: 'GiB' });
    const change = (next: Amount) => {
        setAmount(next);
        onChange({ mode: 'custom', ...next });
    };
    return (
        <RadioRow<QuotaValue['mode']>
            label={t('users.quota')}
            value={value.mode}
            error={error}
            onChange={mode => onChange(mode === 'custom' ? { mode, ...amount } : { mode })}
            options={[
                { value: 'default', label: t('users.siteDefault') },
                { value: 'unlimited', label: t('users.quotaUnlimited') },
                {
                    value: 'custom',
                    label: t('users.quotaCustom'),
                    control: (_, errorId) => (
                        <div className='flex gap-2'>
                            <input
                                aria-label={t('users.quotaAmount')}
                                inputMode='decimal'
                                autoComplete='off'
                                className={`${INPUT_INLINE} w-24 text-right`}
                                value={amount.amount}
                                aria-invalid={error !== null || undefined}
                                aria-describedby={errorId}
                                onChange={e => change({ ...amount, amount: e.currentTarget.value })}
                            />
                            <select
                                aria-label={t('users.quotaUnit')}
                                className={INPUT_INLINE}
                                value={amount.unit}
                                onChange={e => change({ ...amount, unit: e.currentTarget.value as QuotaUnit })}
                            >
                                {Object.keys(UNITS).map(u => (
                                    <option key={u} value={u}>
                                        {u}
                                    </option>
                                ))}
                            </select>
                        </div>
                    ),
                },
            ]}
        />
    );
}
