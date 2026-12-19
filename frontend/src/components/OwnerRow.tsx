import { useTranslation } from 'react-i18next';
import type { Destination } from '../lib/uploadSettings';
import { RadioRow, type RadioChoice } from './RadioRow';
import { INPUT_INLINE } from './styles';

/** A group that can own a file. */
export interface GroupOption {
    id: number;
    name: string;
}

/** The choice of one of the groups by its name. */
export function GroupSelect({
    labelledBy,
    groups,
    value,
    onChange,
}: {
    labelledBy: string;
    groups: readonly GroupOption[];
    value: number;
    onChange: (id: number) => void;
}) {
    return (
        <select
            className={`${INPUT_INLINE} sm:max-w-64`}
            aria-labelledby={labelledBy}
            value={value}
            onChange={e => onChange(Number(e.currentTarget.value))}
        >
            {groups.map(g => (
                <option key={g.id} value={g.id}>
                    {g.name}
                </option>
            ))}
        </select>
    );
}

/**
 * The row that chooses where a file is kept: with the files of the user,
 * with one of the groups or in the shared area, side by side. There is no
 * row when only one of them can be chosen.
 */
export function OwnerRow({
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
    const groupId = value.kind === 'group' ? value.groupId : (groups[0]?.id ?? 0);
    const options: RadioChoice<Destination['kind']>[] = [{ value: 'mine', label: t('limits.ownerMine') }];
    if (groups.length === 1) {
        options.push({ value: 'group', label: `${t('limits.ownerGroup')}: ${groups[0].name}` });
    } else if (groups.length > 1) {
        options.push({
            value: 'group',
            label: t('limits.ownerGroup'),
            control: labelId => (
                <GroupSelect
                    labelledBy={labelId}
                    groups={groups}
                    value={groupId}
                    onChange={id => onChange({ kind: 'group', groupId: id })}
                />
            ),
        });
    }
    if (canShared) {
        options.push({
            value: 'shared',
            label: t('owner.shared'),
            note: `${t('owner.shared')}: ${t('owner.sharedDescription')}`,
        });
    }
    return (
        <RadioRow
            label={t('limits.owner')}
            value={value.kind}
            options={options}
            onChange={kind => onChange(kind === 'group' ? { kind, groupId } : { kind })}
        />
    );
}
