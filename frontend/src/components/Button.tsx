import type { ButtonHTMLAttributes, Ref } from 'react';
import { Icon } from './Icon';
import { FOCUS_RING } from './styles';

export type ButtonVariant = 'primary' | 'secondary' | 'danger' | 'ghost';

const VARIANTS: Record<ButtonVariant, string> = {
    primary: 'bg-accent text-accent-contrast hover:bg-accent-hover',
    secondary: 'border border-line-strong bg-surface text-ink hover:bg-subtle',
    danger: 'bg-danger text-danger-contrast hover:opacity-90',
    ghost: 'text-ink hover:bg-subtle',
};

/** The classes of a button of variant, also for links that look like buttons. */
export function buttonClass(variant: ButtonVariant = 'secondary', size: 'sm' | 'md' = 'md'): string {
    const pad = size === 'sm' ? 'px-2.5 py-1.5 text-xs' : 'px-4 py-2 text-sm';
    return (
        `inline-flex items-center justify-center gap-1.5 rounded-md font-medium transition-colors ` +
        `disabled:cursor-not-allowed disabled:opacity-60 ${pad} ${VARIANTS[variant]} ${FOCUS_RING}`
    );
}

export interface ButtonProps extends ButtonHTMLAttributes<HTMLButtonElement> {
    variant?: ButtonVariant;
    size?: 'sm' | 'md';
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
            {icon !== undefined && <Icon name={icon} className={size === 'sm' ? 'text-base' : 'text-lg'} />}
            {children}
        </button>
    );
}
