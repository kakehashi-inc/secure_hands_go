/**
 * A thin progress bar; the native element, so no inline style is needed.
 * A max of 0 shows a full bar.
 */
export function ProgressBar({
    value,
    max,
    label,
    className = 'w-full',
}: {
    value: number;
    max: number;
    label: string;
    className?: string;
}) {
    return (
        <progress
            value={max === 0 ? 1 : Math.min(value, max)}
            max={max === 0 ? 1 : max}
            aria-label={label}
            className={`h-1.5 overflow-hidden rounded-full bg-subtle [&::-moz-progress-bar]:bg-accent [&::-webkit-progress-bar]:bg-subtle [&::-webkit-progress-value]:bg-accent ${className}`}
        />
    );
}
