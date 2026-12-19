import { useTranslation } from 'react-i18next';
import { PERMISSIONS, type Permission } from '../api/types';
import { Checkbox } from './Field';

/** The permissions that a manage permission brings with it. */
const VIEW_OF: Partial<Record<Permission, Permission>> = {
    'shared.manage': 'shared.view',
    'others.manage': 'others.view',
};

/**
 * Adds or removes permission in value: a manage permission adds its view
 * permission, and removing a view permission removes its manage permission.
 */
export function togglePermission(value: readonly Permission[], permission: Permission, on: boolean): Permission[] {
    const set = new Set(value);
    if (on) {
        set.add(permission);
        const view = VIEW_OF[permission];
        if (view !== undefined) {
            set.add(view);
        }
    } else {
        set.delete(permission);
        for (const [manage, view] of Object.entries(VIEW_OF)) {
            if (view === permission) {
                set.delete(manage as Permission);
            }
        }
    }
    return PERMISSIONS.filter(p => set.has(p));
}

/**
 * The check boxes of the seven permissions with their descriptions. label
 * names the group where no row or heading around it does.
 */
export function PermissionChecks({
    label,
    value,
    onChange,
    disabled,
}: {
    label?: string;
    value: readonly Permission[];
    onChange: (value: Permission[]) => void;
    disabled?: boolean;
}) {
    const { t } = useTranslation();
    return (
        <div
            role={label !== undefined ? 'group' : undefined}
            aria-label={label}
            className='grid gap-x-6 gap-y-2.5 pt-2 sm:grid-cols-2'
        >
            {PERMISSIONS.map(p => (
                <Checkbox
                    key={p}
                    label={t(`permissions.${p}`)}
                    description={t(`permissions.help.${p}`)}
                    checked={value.includes(p)}
                    disabled={disabled}
                    onChange={e => onChange(togglePermission(value, p, e.currentTarget.checked))}
                />
            ))}
        </div>
    );
}
