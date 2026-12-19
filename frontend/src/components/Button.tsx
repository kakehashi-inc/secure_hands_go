import type { ButtonHTMLAttributes, Ref } from 'react';
import { Icon } from './Icon';
import { FOCUS_RING } from './styles';

export type ButtonVariant = 'primary' | 'secondary' | 'danger' | 'danger-solid' | 'ghost';

export type ButtonSize = 'xs' | 'sm' | 'md' | 'lg';

// The transparent border shows the edge of a button in forced colors. danger
// leads to a destructive operation, danger-solid runs it.
const VARIANTS: Record<ButtonVariant, string> = {
    primary: 'border border-transparent bg-accent text-accent-contrast hover:bg-accent-hover',
    secondary: 'border border-transparent bg-subtle text-ink hover:bg-accent-soft',
    danger: 'border border-transparent bg-subtle text-danger hover:bg-danger-soft',
    'danger-solid': 'border border-transparent bg-danger text-danger-contrast hover:opacity-90',
    ghost: 'text-accent hover:bg-accent-soft hover:text-accent-hover',
};

const SIZES: Record<ButtonSize, string> = {
    xs: 'min-h-11 px-2.5 py-1.5 text-sm lg:min-h-10',
    sm: 'min-h-11 px-4 py-1.5 text-sm lg:min-h-10',
    md: 'min-h-11 px-5 py-1.5 text-base lg:min-h-10',
    lg: 'min-h-13 px-10 py-2.5 text-lg',
};

/** The classes of a button of variant, also for links that look like buttons. */
export function buttonClass(variant: ButtonVariant = 'secondary', size: ButtonSize = 'md'): string {
    return (
        `inline-flex items-center justify-center gap-1.5 rounded-full text-center font-medium transition-colors sm:whitespace-nowrap ` +
        `disabled:cursor-not-allowed disabled:opacity-60 ${SIZES[size]} ${VARIANTS[variant]} ${FOCUS_RING}`
    );
}

export interface ButtonProps extends ButtonHTMLAttributes<HTMLButtonElement> {
    variant?: ButtonVariant;
    size?: ButtonSize;
    /** A Material Icons name shown before the text. */
    icon?: string;
    /** Shows the button busy and disabled. */
    busy?: boolean;
    ref?: Ref<HTMLButtonElement>;
}

/** A button of the design system; type is "button" unless given. */
export function Button({
    variant = 'secondary',
    size = 'md',
    icon,
    busy = false,
    className = '',
    type = 'button',
    disabled,
    children,
    ...rest
}: ButtonProps) {
    return (
        <button
            type={type}
            className={`${buttonClass(variant, size)} ${className}`}
            disabled={disabled || busy}
            aria-busy={busy || undefined}
            {...rest}
        >
            {icon !== undefined && (
                <Icon name={icon} className={size === 'xs' || size === 'sm' ? 'text-lg' : 'text-xl'} />
            )}
            {children}
        </button>
    );
}
