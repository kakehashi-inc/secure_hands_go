// The fields of the expiry, the download limit and the owner of a file,
// shared by the upload panel, the duplicate dialog and the file detail.
import { useTranslation } from 'react-i18next';
import { DateTimeField } from '../../components/DateTimeField';
import { RadioGroup, SelectField, TextField } from '../../components/Field';
import { Icon } from '../../components/Icon';
import { formatDuration } from '../../i18n/format';
import type { DateTimeValue } from '../../lib/dateTimeInput';
import {
    DAY_SECONDS,
    downloadPresets,
    expiryDurations,
    maxDownloads,
    type Destination,
    type DownloadsChoice,
    type ExpiryChoice,
    type UploadPolicy,
} from '../../lib/uploadSettings';

/** An extra first option of a field, such as "Keep" or "Same as the original". */
export interface ExtraOption {
    value: string;
    label: string;
}

/** Returns the option value of an expiry choice ('' for none chosen). */
export function expiryCode(c: ExpiryChoice | null): string {
    if (c === null) {
        return '';
    }
    return c.kind === 'seconds' ? `s:${c.seconds}` : c.kind;
}

/** Returns the expiry choice of an option value, or null for '' and the extra options. */
export function expiryFromCode(code: string): ExpiryChoice | null {
    if (code.startsWith('s:')) {
        return { kind: 'seconds', seconds: Number(code.slice(2)) };
    }
    return code === 'none' || code === 'custom' ? { kind: code } : null;
}

/** Returns the option value of a download choice ('' for none chosen). */
export function downloadsCode(c: DownloadsChoice | null, presets: readonly number[]): string {
    if (c === null) {
        return '';
    }
    if (c.kind === 'unlimited') {
        return 'unlimited';
    }
    return presets.includes(c.count) ? `n:${c.count}` : 'custom';
}

/** The expiry: none chosen, the presets, no expiry and a date to enter. */
export function ExpiryField({
    policy,
    code,
    onCode,
    custom,
    onCustom,
    timeZone,
    extraSeconds,
    extra = [],
    error,
    required = true,
}: {
    policy: UploadPolicy;
    code: string;
    onCode: (code: string) => void;
    custom: DateTimeValue;
    onCustom: (v: DateTimeValue) => void;
    timeZone: string;
    /** Another allowed duration to offer (the last value). */
    extraSeconds?: number;
    extra?: readonly ExtraOption[];
    error?: string | null;
    required?: boolean;
}) {
    const { t, i18n } = useTranslation();
    const label = (s: number) =>
        s % DAY_SECONDS === 0
            ? t('limits.days', { count: s / DAY_SECONDS })
            : (formatDuration(s, i18n.language) ?? t('limits.days', { count: 0 }));
    return (
        <div className='space-y-3'>
            <SelectField
                label={t('limits.expiry')}
                value={code}
                onChange={e => onCode(e.currentTarget.value)}
                error={code === 'custom' ? null : error}
            >
                {required && code === '' && <option value=''>{t('limits.choose')}</option>}
                {extra.map(o => (
                    <option key={o.value} value={o.value}>
                        {o.label}
                    </option>
                ))}
                {expiryDurations(policy, extraSeconds).map(s => (
                    <option key={s} value={`s:${s}`}>
                        {label(s)}
                    </option>
                ))}
                {policy.allow_no_expiry && <option value='none'>{t('limits.noExpiry')}</option>}
                <option value='custom'>{t('limits.customDate')}</option>
            </SelectField>
            {code === 'custom' && (
                <DateTimeField
                    legend={t('limits.expiryDate')}
                    value={custom}
                    onChange={onCustom}
                    timeZone={timeZone}
                    error={error}
                />
            )}
        </div>
    );
}

/** The download limit: none chosen, the presets, unlimited and a number to enter. */
export function DownloadsField({
    policy,
    code,
    onCode,
    count,
    onCount,
    extra = [],
    error,
    required = true,
}: {
    policy: UploadPolicy;
    code: string;
    onCode: (code: string) => void;
    /** The number typed for a custom limit. */
    count: string;
    onCount: (v: string) => void;
    extra?: readonly ExtraOption[];
    error?: string | null;
    required?: boolean;
}) {
    const { t } = useTranslation();
    return (
        <div className='space-y-3'>
            <SelectField
                label={t('limits.downloads')}
                value={code}
                onChange={e => onCode(e.currentTarget.value)}
                error={code === 'custom' ? null : error}
            >
                {required && code === '' && <option value=''>{t('limits.choose')}</option>}
                {extra.map(o => (
                    <option key={o.value} value={o.value}>
                        {o.label}
                    </option>
                ))}
                {downloadPresets(policy).map(n => (
                    <option key={n} value={`n:${n}`}>
                        {t('limits.times', { count: n })}
                    </option>
                ))}
                {policy.allow_unlimited_downloads && <option value='unlimited'>{t('limits.unlimited')}</option>}
                <option value='custom'>{t('limits.customCount')}</option>
            </SelectField>
            {code === 'custom' && (
                <TextField
                    label={t('limits.count')}
                    inputMode='numeric'
                    value={count}
                    onChange={e => onCount(e.currentTarget.value.replace(/\D/g, ''))}
                    description={t('limits.countRange', { max: maxDownloads(policy) })}
                    error={error}
                />
            )}
        </div>
    );
}

/** Reads the download choice of an option value and the typed count, or null when it is not one. */
export function downloadsFromCode(code: string, count: string): DownloadsChoice | null {
    if (code === 'unlimited') {
        return { kind: 'unlimited' };
    }
    if (code.startsWith('n:')) {
        return { kind: 'count', count: Number(code.slice(2)) };
    }
    if (code === 'custom' && /^\d{1,7}$/.test(count)) {
        return { kind: 'count', count: Number(count) };
    }
    return null;
}

/** A group that can own a new file. */
export interface GroupOption {
    id: number;
    name: string;
}

/** The owner of a new file: the user, one of the groups, or the shared area. */
export function DestinationField({
    value,
    onChange,
    groups,
    canShared,
}: {
    value: Destination;
    onChange: (d: Destination) => void;
    groups: readonly GroupOption[];
    canShared: boolean;
}) {
    const { t } = useTranslation();
    if (groups.length === 0 && !canShared) {
        return null;
    }
    type Kind = Destination['kind'];
    const options: { value: Kind; label: React.ReactNode; description?: string }[] = [
        { value: 'mine', label: t('limits.ownerMine') },
    ];
    if (groups.length > 0) {
        options.push({
            value: 'group',
            label: (
                <span className='inline-flex items-center gap-1'>
                    <Icon name='group' className='text-base text-muted' />
                    {t('limits.ownerGroup')}
                </span>
            ),
        });
    }
    if (canShared) {
        options.push({
            value: 'shared',
            label: (
                <span className='inline-flex items-center gap-1'>
                    <Icon name='workspaces' className='text-base text-muted' />
                    {t('owner.shared')}
                </span>
            ),
            description: t('owner.sharedDescription'),
        });
    }
    return (
        <div className='space-y-3'>
            <RadioGroup<Kind>
                legend={t('limits.owner')}
                name='destination'
                value={value.kind}
                options={options}
                onChange={k => {
                    if (k === 'group') {
                        onChange({ kind: 'group', groupId: groups[0].id });
                    } else {
                        onChange({ kind: k } as Destination);
                    }
                }}
            />
            {value.kind === 'group' && groups.length > 1 && (
                <SelectField
                    label={t('limits.group')}
                    value={String(value.groupId)}
                    onChange={e => onChange({ kind: 'group', groupId: Number(e.currentTarget.value) })}
                >
                    {groups.map(g => (
                        <option key={g.id} value={g.id}>
                            {g.name}
                        </option>
                    ))}
                </SelectField>
            )}
            {value.kind === 'group' && groups.length === 1 && (
                <p className='flex items-center gap-1 text-sm'>
                    <Icon name='group' className='text-base text-muted' />
                    {groups[0].name}
                </p>
            )}
        </div>
    );
}
