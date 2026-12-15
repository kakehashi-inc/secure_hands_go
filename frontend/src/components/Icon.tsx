/** A Material Icons glyph by its ligature name; hidden from screen readers. */
export function Icon({ name, className = '' }: { name: string; className?: string }) {
    return (
        <span className={`material-icons shrink-0 select-none ${className}`} aria-hidden='true'>
            {name}
        </span>
    );
}
