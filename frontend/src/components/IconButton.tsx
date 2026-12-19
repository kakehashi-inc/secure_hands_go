import type { ButtonHTMLAttributes } from 'react';
import { Icon } from './Icon';
import { ICON_BUTTON, INPUT_ICON_BUTTON } from './styles';

/** A button that shows an icon only, with its name as a tooltip. */
export function IconButton({
    icon,
    label,
    inInput = false,
    ...rest
}: {
    icon: string;
    label: string;
    /** The button lies inside a text input. */
    inInput?: boolean;
} & Omit<ButtonHTMLAttributes<HTMLButtonElement>, 'type' | 'className'>) {
    return (
        <button
            type='button'
            className={inInput ? INPUT_ICON_BUTTON : ICON_BUTTON}
            aria-label={label}
            title={label}
            {...rest}
        >
            <Icon name={icon} className='text-xl' />
        </button>
    );
}
