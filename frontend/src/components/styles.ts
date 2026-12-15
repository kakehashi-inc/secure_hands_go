// Class names shared by the components, built from the design tokens of
// tailwind.config.js.

/** The focus ring of every interactive element. */
export const FOCUS_RING = 'focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent';

/** Text inputs, selects and text areas. */
export const INPUT =
    'block w-full rounded-md border border-line-strong bg-surface px-3 py-2 text-sm text-ink ' +
    'focus-visible:outline-2 focus-visible:outline-offset-0 focus-visible:outline-accent ' +
    'aria-[invalid=true]:border-danger disabled:cursor-not-allowed disabled:opacity-60';

/** A raised panel. */
export const CARD = 'rounded-lg border border-line bg-surface';

/** Links in running text. */
export const TEXT_LINK = `rounded text-accent underline underline-offset-2 hover:text-accent-hover ${FOCUS_RING}`;
