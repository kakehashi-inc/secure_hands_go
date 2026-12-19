// Class names shared by the components, built from the design tokens of
// tailwind.config.js.

/** The focus ring of every interactive element. */
export const FOCUS_RING = 'focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent';

/** The height of inputs and buttons: 44 pixels, and 40 from the lg width. */
export const CONTROL_HEIGHT = 'min-h-11 lg:min-h-10';

/** The colors of inputs; inside an element with data-off they show that the value is not used. */
const INPUT_COLORS =
    'border border-line-strong bg-surface text-ink placeholder:text-muted in-data-off:border-line ' +
    'in-data-off:bg-subtle in-data-off:text-muted aria-invalid:border-danger';

/** Text inputs, selects and text areas, without their width. */
export const INPUT_INLINE =
    `block max-w-full ${CONTROL_HEIGHT} rounded-md px-3 py-1.5 text-base text-ellipsis ${INPUT_COLORS} focus-visible:outline-2 ` +
    'focus-visible:outline-offset-0 focus-visible:outline-accent disabled:cursor-not-allowed disabled:opacity-60';

/** Text inputs, selects and text areas that fill their container. */
export const INPUT = `w-full ${INPUT_INLINE}`;

/** Check boxes and radio buttons. */
export const CHECK = `size-5 shrink-0 accent-accent ${FOCUS_RING}`;

/** A raised panel. The transparent border shows its edge in forced colors. */
export const CARD = 'rounded-lg border border-transparent bg-surface shadow-card';

/** The form of a page with a single thing to do: one narrow column in the middle. */
export const FOCUS_FORM = 'w-full max-w-sm space-y-5 text-left';

/** A panel over the page, such as a menu; it appears with a short movement. */
export const POPUP =
    'rounded-lg border border-transparent bg-raised text-ink shadow-panel animate-appear motion-reduce:animate-none';

/** A round button that shows only an icon. */
export const ICON_BUTTON =
    'inline-flex size-11 shrink-0 items-center justify-center rounded-full text-muted transition-colors ' +
    `hover:bg-subtle hover:text-ink disabled:opacity-40 lg:size-10 ${FOCUS_RING}`;

/** A button that shows an icon only at the end of a text input, over its right padding. */
export const INPUT_ICON_BUTTON =
    'inline-flex h-full w-11 items-center justify-center rounded-md text-muted transition-colors hover:text-ink ' +
    `lg:w-10 ${FOCUS_RING}`;

/** An entry of a menu. */
export const MENU_ENTRY =
    `flex w-full ${CONTROL_HEIGHT} items-center gap-3 rounded-md px-3 py-2 text-left text-base transition-colors ` +
    `hover:bg-subtle ${FOCUS_RING}`;

/** The row of the choices of which one is chosen. */
export const SEGMENTS = 'inline-flex max-w-full flex-wrap gap-0.5 rounded-xl bg-subtle p-1';

/** A choice of SEGMENTS; only the chosen one has an edge in forced colors. */
export function segmentClass(chosen: boolean): string {
    return (
        'inline-flex min-h-10 items-center rounded-full px-4 py-1 text-base font-medium transition-colors sm:whitespace-nowrap ' +
        'lg:min-h-8 ' +
        (chosen ? 'border border-transparent bg-chosen text-ink shadow-card' : 'm-px text-muted hover:text-ink')
    );
}

/** Links in running text. */
export const TEXT_LINK = `rounded text-accent underline underline-offset-2 hover:text-accent-hover ${FOCUS_RING}`;

/** The row of the tabs of a page. */
export const TAB_LIST = 'flex flex-wrap gap-x-1 border-b border-line';

/** A tab; the chosen one is underlined. */
export function tabClass(chosen: boolean): string {
    return (
        `-mb-px inline-flex ${CONTROL_HEIGHT} items-center px-3 text-base font-medium sm:whitespace-nowrap ` +
        `transition-colors ${FOCUS_RING} ` +
        (chosen ? 'border-b-2 border-accent text-ink' : 'text-muted hover:text-ink')
    );
}

/** The colors of what is chosen or on, with the highlight of the system in forced colors. */
export const CHOSEN =
    'bg-accent-soft text-ink forced-colors:bg-highlight forced-colors:text-highlight-ink ' +
    'forced-colors:forced-color-adjust-none';

/** A pill that turns a condition on and off. */
export function chipClass(on: boolean): string {
    return (
        `inline-flex ${CONTROL_HEIGHT} items-center gap-1 rounded-full border px-3 text-sm font-medium ` +
        `transition-colors ${FOCUS_RING} ` +
        (on ? `border-accent ${CHOSEN}` : 'border-line-strong text-muted hover:bg-subtle hover:text-ink')
    );
}
